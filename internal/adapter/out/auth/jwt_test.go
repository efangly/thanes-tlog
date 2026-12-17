package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"foam/internal/domain"
)

const secret = "test-secret-at-least-16-chars"

func sign(t *testing.T, method jwt.SigningMethod, key any, c jwt.MapClaims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(method, c).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVerify(t *testing.T) {
	v, err := NewHMAC(secret, "auth-srv", "foam", DefaultClaims())
	if err != nil {
		t.Fatal(err)
	}
	base := func() jwt.MapClaims {
		return jwt.MapClaims{"sub": "u1", "iss": "auth-srv", "aud": "foam", "exp": time.Now().Add(time.Hour).Unix(),
			"tenantId": "t1", "departmentIds": []string{"d1", "d2"}, "id": "u1", "role": "viewer",
			"products": []string{"smtrack", "tlog"}}
	}
	hs := func(c jwt.MapClaims) string { return sign(t, jwt.SigningMethodHS256, []byte(secret), c) }
	mut := func(f func(jwt.MapClaims)) string { c := base(); f(c); return hs(c) }

	p, err := v.Verify(context.Background(), hs(base()))
	if err != nil || p.TenantID != "t1" || len(p.DepartmentIDs) != 2 || p.DepartmentIDs[0] != "d1" || p.Role != "viewer" || p.Subject != "u1" || p.IsAdmin() {
		t.Fatalf("valid token: %+v %v", p, err)
	}

	bad := map[string]string{
		"wrong secret":      sign(t, jwt.SigningMethodHS256, []byte("another-secret-16-chars!"), base()),
		"expired":           mut(func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }),
		"no exp":            mut(func(c jwt.MapClaims) { delete(c, "exp") }),
		"wrong issuer":      mut(func(c jwt.MapClaims) { c["iss"] = "evil" }),
		"wrong audience":    mut(func(c jwt.MapClaims) { c["aud"] = "other" }),
		"no tenant":         mut(func(c jwt.MapClaims) { delete(c, "tenantId") }),
		"non-admin no dept": mut(func(c jwt.MapClaims) { delete(c, "departmentIds") }),
		"garbage":           "not.a.jwt",
	}
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, base()).SignedString(jwt.UnsafeAllowNoneSignatureType)
	bad["alg=none"] = none
	for name, tok := range bad {
		if _, err := v.Verify(context.Background(), tok); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}

	for name, tc := range map[string]struct {
		products any
		want     error
	}{
		"no products claim": {nil, domain.ErrUnauthorized},
		"no product":        {[]string{}, domain.ErrForbidden},
		"other product":     {[]string{"smtrack"}, domain.ErrForbidden},
	} {
		tok := mut(func(c jwt.MapClaims) {
			delete(c, "products")
			if tc.products != nil {
				c["products"] = tc.products
			}
		})
		if _, err := v.Verify(context.Background(), tok); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}

	adm := mut(func(c jwt.MapClaims) { delete(c, "departmentIds"); c["role"] = "SUPER" })
	if p, err := v.Verify(context.Background(), adm); err != nil || !p.IsAdmin() {
		t.Errorf("admin without department: %+v %v", p, err)
	}
}

func TestIssuerAudienceOptional(t *testing.T) {
	v, _ := NewHMAC(secret, "", "", DefaultClaims())
	tok := sign(t, jwt.SigningMethodHS256, []byte(secret), jwt.MapClaims{"exp": time.Now().Add(time.Hour).Unix(),
		"tenantId": "t1", "role": "super", "products": []string{"tlog"}})
	if _, err := v.Verify(context.Background(), tok); err != nil {
		t.Fatalf("no iss/aud configured should not require them: %v", err)
	}
	if _, err := NewHMAC("short", "", "", DefaultClaims()); err == nil {
		t.Error("short secret must be rejected")
	}
}
