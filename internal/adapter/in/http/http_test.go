package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	httpin "foam/internal/adapter/in/http"
	"foam/internal/adapter/out/eventbus"
	configsvc "foam/internal/app/config"
	devicesvc "foam/internal/app/device"
	firmwaresvc "foam/internal/app/firmware"
	tripsvc "foam/internal/app/trip"
	"foam/internal/domain"
	"foam/internal/testutil"
)

// tokenVerifier maps "Bearer <name>" to a principal.
type tokenVerifier map[string]domain.Principal

func (v tokenVerifier) Verify(_ context.Context, t string) (*domain.Principal, error) {
	if t == "noproduct" {
		return nil, fmt.Errorf("%w: product is not enabled for this tenant", domain.ErrForbidden)
	}
	p, ok := v[t]
	if !ok {
		return nil, domain.ErrUnauthorized
	}
	return &p, nil
}

func newServer(t *testing.T) (*httpin.Server, *testutil.Publisher) { return newServerAt(t, "") }

func newServerAt(t *testing.T, base string) (*httpin.Server, *testutil.Publisher) {
	t.Helper()
	devs := testutil.NewDeviceRepo(
		domain.Device{SN: "A1", TenantID: "t1", DepartmentID: "d1", Settings: json.RawMessage(`{"editable":["upload_period_s"],"trip_locked":[]}`)},
		domain.Device{SN: "A2", TenantID: "t1", DepartmentID: "d2"},
		domain.Device{SN: "B1", TenantID: "t2", DepartmentID: "d9"},
	)
	trips := testutil.NewTripRepo()
	_, _ = trips.SaveChunk(context.Background(), domain.Chunk{SN: "A1", TripID: "trip-a1", Last: true, To: 1,
		Rows: []domain.Record{{Seq: 0, SN: "A1", TripID: "trip-a1", Event: "SAMPLE"}, {Seq: 1, SN: "A1", TripID: "trip-a1", Event: "ALARM_HIGH"}}})
	pub := &testutil.Publisher{}
	fw, files := testutil.NewFirmwareRepo(), testutil.NewFileStore()
	s := httpin.New(httpin.Deps{
		BasePath: base,
		Devices:  devicesvc.New(devs),
		Configs:  configsvc.New(devs, &testutil.ConfigRepo{}, pub, testutil.PlainBox{}),
		Trips:    tripsvc.New(devs, trips),
		Firmware: firmwaresvc.New(devs, fw, pub, files),
		Bus:      eventbus.New(),
		Verifier: tokenVerifier{
			"super1":  {Subject: "u0", TenantID: "t1", Role: domain.RoleAdmin, RawRole: "SUPER"},
			"admin1":  {Subject: "u1", TenantID: "t1", Role: domain.RoleAdmin},
			"viewer1": {Subject: "u2", TenantID: "t1", DepartmentIDs: []string{"d1"}, Role: "viewer"},
			"admin2":  {Subject: "u3", TenantID: "t2", Role: domain.RoleAdmin},
		},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return s, pub
}

func do(t *testing.T, s *httpin.Server, method, path, token, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.App().Test(req, fiber.TestConfig{Timeout: 5 * time.Second, FailOnTimeout: true})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestAuthRequired(t *testing.T) {
	s, _ := newServer(t)
	for _, tok := range []string{"", "bogus"} {
		if code, _ := do(t, s, "GET", "/api/v1/devices", tok, ""); code != nethttp.StatusUnauthorized {
			t.Errorf("token %q: %d", tok, code)
		}
	}
	if code, _ := do(t, s, "GET", "/healthz", "", ""); code != 200 {
		t.Errorf("healthz must be public: %d", code)
	}
}

// A tenant without the product must not look signed out: clients refresh on 401.
func TestProductNotEnabledIsForbidden(t *testing.T) {
	s, _ := newServer(t)
	for _, path := range []string{"/api/v1/devices", "/api/v1/stream"} {
		if code, _ := do(t, s, "GET", path, "noproduct", ""); code != nethttp.StatusForbidden {
			t.Errorf("%s: got %d, want 403", path, code)
		}
	}
}

func TestTenantAndDepartmentScoping(t *testing.T) {
	s, _ := newServer(t)
	count := func(tok string) int {
		_, body := do(t, s, "GET", "/api/v1/devices", tok, "")
		var ds []map[string]any
		_ = json.Unmarshal([]byte(body), &ds)
		return len(ds)
	}
	if n := count("admin1"); n != 2 {
		t.Errorf("tenant admin sees its tenant's devices only, got %d", n)
	}
	if n := count("viewer1"); n != 1 {
		t.Errorf("department viewer sees its department only, got %d", n)
	}
	if code, _ := do(t, s, "GET", "/api/v1/devices/B1", "admin1", ""); code != 404 {
		t.Errorf("cross-tenant device must be 404, got %d", code)
	}
	if code, _ := do(t, s, "GET", "/api/v1/devices/A2", "viewer1", ""); code != 404 {
		t.Errorf("other department must be 404, got %d", code)
	}
	if code, _ := do(t, s, "GET", "/api/v1/trips/trip-a1/records", "admin2", ""); code != 404 {
		t.Errorf("cross-tenant trip records must be 404, got %d", code)
	}
}

func TestRegisterDeviceBindsTenantFromToken(t *testing.T) {
	s, _ := newServer(t)
	code, body := do(t, s, "POST", "/api/v1/devices", "admin2", `{"sn":"NEW1","department_id":"d9","name":"fridge"}`)
	if code != 201 || !strings.Contains(body, `"tenant_id":"t2"`) {
		t.Fatalf("register: %d %s", code, body)
	}
	if code, _ := do(t, s, "POST", "/api/v1/devices", "admin2", `{"sn":"NEW1","department_id":"d9"}`); code != 409 {
		t.Errorf("duplicate sn: %d", code)
	}
	if code, _ := do(t, s, "POST", "/api/v1/devices", "viewer1", `{"sn":"X","department_id":"d1"}`); code != 403 {
		t.Errorf("non-admin register: %d", code)
	}
	if code, _ := do(t, s, "POST", "/api/v1/devices", "admin1", `{"sn":"X","department_id":"d1","tenant_id":"t2"}`); code != 400 {
		t.Errorf("client-supplied tenant_id must be rejected: %d", code)
	}
}

func TestEventsViewFiltersSamples(t *testing.T) {
	s, _ := newServer(t)
	code, body := do(t, s, "GET", "/api/v1/devices/A1/events", "admin1", "")
	if code != 200 || !strings.Contains(body, "ALARM_HIGH") || strings.Contains(body, `"SAMPLE"`) {
		t.Fatalf("events: %d %s", code, body)
	}
}

func TestPushConfigEndpoint(t *testing.T) {
	s, pub := newServer(t)
	code, body := do(t, s, "POST", "/api/v1/devices/A1/config", "admin1", `{"config":{"upload_period_s":600}}`)
	if code != 202 || len(pub.Sent) != 1 || pub.Sent[0].Kind != "config" {
		t.Fatalf("push: %d %s %+v", code, body, pub.Sent)
	}
	if code, _ := do(t, s, "POST", "/api/v1/devices/A1/config", "admin1", `{"config":{"nope":1}}`); code != 400 {
		t.Errorf("non-editable: %d", code)
	}
	if code, _ := do(t, s, "POST", "/api/v1/devices/A1/config", "admin1", `{"cfg":{}}`); code != 400 {
		t.Errorf("unknown field: %d", code)
	}
	if code, _ := do(t, s, "POST", "/api/v1/devices/A1/config", "viewer1", `{"config":{"upload_period_s":1}}`); code != 403 {
		t.Errorf("viewer: %d", code)
	}
}

func TestBasePathPrefixesEveryRoute(t *testing.T) {
	s, _ := newServerAt(t, "/tlog")
	if code, _ := do(t, s, "GET", "/tlog/healthz", "", ""); code != 200 {
		t.Errorf("prefixed healthz: %d", code)
	}
	if code, _ := do(t, s, "GET", "/tlog/api/v1/devices", "admin1", ""); code != 200 {
		t.Errorf("prefixed api: %d", code)
	}
	if code, _ := do(t, s, "GET", "/tlog/api/v1/devices", "", ""); code != 401 {
		t.Errorf("prefixed api must still require auth: %d", code)
	}
	if code, _ := do(t, s, "GET", "/api/v1/devices", "admin1", ""); code != 404 {
		t.Errorf("unprefixed path must not be served: %d", code)
	}
}

func TestDeletedSNStaysWithItsTenant(t *testing.T) {
	s, _ := newServer(t)
	if code, _ := do(t, s, "DELETE", "/api/v1/devices/A1", "admin1", ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := do(t, s, "POST", "/api/v1/devices", "admin2", `{"sn":"A1","department_id":"d9"}`); code != 409 {
		t.Errorf("another tenant must not claim a deleted sn: %d", code)
	}
	if code, _ := do(t, s, "GET", "/api/v1/devices/A1/trips", "admin2", ""); code != 404 {
		t.Errorf("history must stay hidden from another tenant: %d", code)
	}
	if code, _ := do(t, s, "POST", "/api/v1/devices", "admin1", `{"sn":"A1","department_id":"d1"}`); code != 201 {
		t.Errorf("the owning tenant may register it again: %d", code)
	}
}

func TestCORSPreflightNeedsNoToken(t *testing.T) {
	s, _ := newServerAt(t, "/tlog")
	req := httptest.NewRequest("OPTIONS", "/tlog/api/v1/devices", nil)
	req.Header.Set("Origin", "https://app.example")
	req.Header.Set("Access-Control-Request-Method", "GET")
	req.Header.Set("Access-Control-Request-Headers", "authorization")
	resp, err := s.App().Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("preflight: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestPanicBecomes500(t *testing.T) {
	s := httpin.New(httpin.Deps{
		Ready: func() error { panic("boom") },
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	code, body := do(t, s, "GET", "/readyz", "", "")
	if code != 500 || strings.Contains(body, "boom") {
		t.Fatalf("got %d %s", code, body)
	}
}
