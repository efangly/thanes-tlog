// Package auth verifies bearer JWTs signed by the auth server with a shared HMAC secret.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/golang-jwt/jwt/v5"

	"foam/internal/domain"
	"foam/internal/port"
)

// Claims names the token claims. Departments is a JSON array of strings (a
// single string is also accepted). AdminRoles are the role values that get
// tenant-wide access.
type Claims struct {
	Subject, Tenant, Departments, Role string
	AdminRoles                         []string
}

func DefaultClaims() Claims {
	return Claims{Subject: "id", Tenant: "tenantId", Departments: "departmentIds", Role: "role",
		AdminRoles: []string{"SUPER", "ADMIN"}}
}

type Verifier struct {
	secret   []byte
	issuer   string
	audience string
	claims   Claims
}

var _ port.TokenVerifier = (*Verifier)(nil)

// NewHMAC verifies HS256/HS384/HS512 tokens with the shared secret. Issuer and
// audience are checked only when non-empty.
func NewHMAC(secret, issuer, audience string, claims Claims) (*Verifier, error) {
	if len(secret) < 16 {
		return nil, errors.New("JWT_SECRET must be at least 16 characters")
	}
	return &Verifier{secret: []byte(secret), issuer: issuer, audience: audience, claims: claims}, nil
}

func (v *Verifier) Verify(_ context.Context, bearer string) (*domain.Principal, error) {
	// Pinning the HMAC family blocks alg=none and RSA/HMAC key-confusion.
	opts := []jwt.ParserOption{jwt.WithValidMethods([]string{"HS256", "HS384", "HS512"}), jwt.WithExpirationRequired()}
	if v.issuer != "" {
		opts = append(opts, jwt.WithIssuer(v.issuer))
	}
	if v.audience != "" {
		opts = append(opts, jwt.WithAudience(v.audience))
	}
	mc := jwt.MapClaims{}
	tok, err := jwt.ParseWithClaims(strings.TrimSpace(bearer), mc,
		func(*jwt.Token) (any, error) { return v.secret, nil }, opts...)
	if err != nil || !tok.Valid {
		return nil, fmt.Errorf("%w: %v", domain.ErrUnauthorized, err)
	}
	if err := checkProduct(mc); err != nil {
		return nil, err
	}
	p := &domain.Principal{
		Subject:       firstNonEmpty(str(mc, v.claims.Subject), str(mc, "sub")),
		TenantID:      str(mc, v.claims.Tenant),
		DepartmentIDs: strs(mc, v.claims.Departments),
		RawRole:       str(mc, v.claims.Role),
	}
	p.Role = p.RawRole
	for _, r := range v.claims.AdminRoles {
		if strings.EqualFold(r, p.RawRole) && p.RawRole != "" {
			p.Role = domain.RoleAdmin
		}
	}
	if p.TenantID == "" {
		return nil, fmt.Errorf("%w: token has no tenant claim", domain.ErrUnauthorized)
	}
	if !p.IsAdmin() && len(p.DepartmentIDs) == 0 {
		return nil, fmt.Errorf("%w: token has no department claim", domain.ErrUnauthorized)
	}
	return p, nil
}

// product is this service's name in the "products" claim of the auth service.
const product = "tlog"

// checkProduct requires the user's tenant to have this product enabled. A token
// without the claim predates it and is unauthorized, so the client refreshes;
// one that lacks the product is forbidden, since refreshing would not help.
func checkProduct(mc jwt.MapClaims) error {
	products, ok := mc["products"].([]any)
	if !ok {
		return fmt.Errorf("%w: token has no products claim", domain.ErrUnauthorized)
	}
	for _, p := range products {
		if p == product {
			return nil
		}
	}
	return fmt.Errorf("%w: product is not enabled for this tenant", domain.ErrForbidden)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// strs reads a claim that is a string array (or a single string).
func strs(m jwt.MapClaims, k string) []string {
	switch v := m[k].(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func str(m jwt.MapClaims, k string) string {
	s, _ := m[k].(string)
	return s
}
