package config

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"foam/internal/domain"
	"foam/internal/testutil"
)

const settings = `{"editable":["upload_period_s","temp_adj_c100","alarm_dwell_s"],"trip_locked":["temp_adj_c100","alarm_dwell_s"]}`

func setup(status string) (*Service, *testutil.Publisher, *testutil.ConfigRepo) {
	devs := testutil.NewDeviceRepo(domain.Device{SN: "S1", TenantID: "t1", DepartmentID: "d1",
		Settings: json.RawMessage(settings), LastStatus: json.RawMessage(status)})
	pub, repo := &testutil.Publisher{}, &testutil.ConfigRepo{}
	return New(devs, repo, pub, testutil.PlainBox{}), pub, repo
}

var admin = domain.Principal{Subject: "u1", TenantID: "t1", Role: domain.RoleAdmin}

func TestPushPublishesIncreasingRevs(t *testing.T) {
	s, pub, _ := setup(`{"trip":{"active":false}}`)
	for want := 1; want <= 2; want++ {
		row, err := s.Push(context.Background(), admin, "S1", domain.ConfigRequest{Config: map[string]any{"upload_period_s": 600}})
		if err != nil || row.Rev != want || row.State != domain.ConfigPending {
			t.Fatalf("push %d: %+v %v", want, row, err)
		}
	}
	var doc struct {
		Rev    int            `json:"rev"`
		Config map[string]any `json:"config"`
	}
	_ = json.Unmarshal([]byte(pub.Sent[1].Body), &doc)
	if pub.Sent[1].Kind != "config" || doc.Rev != 2 || doc.Config["upload_period_s"] != float64(600) {
		t.Fatalf("published: %+v", pub.Sent[1])
	}
}

func TestPushRejectsNonEditableAndTripLocked(t *testing.T) {
	s, _, _ := setup(`{"trip":{"active":true}}`)
	_, err := s.Push(context.Background(), admin, "S1", domain.ConfigRequest{Config: map[string]any{"sample_period_s": 60}})
	if !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("non-editable key: %v", err)
	}
	_, err = s.Push(context.Background(), admin, "S1", domain.ConfigRequest{Config: map[string]any{"temp_adj_c100": -50}})
	if !errors.Is(err, domain.ErrConflict) {
		t.Errorf("trip-locked key during a trip: %v", err)
	}
	if _, err = s.Push(context.Background(), admin, "S1", domain.ConfigRequest{Config: map[string]any{"upload_period_s": 300}}); err != nil {
		t.Errorf("unlocked key during a trip should pass: %v", err)
	}
}

func TestPushWifiEncryptsAtRestButSendsPlaintext(t *testing.T) {
	s, pub, repo := setup(`{}`)
	req := domain.ConfigRequest{Wifi: &domain.WifiChange{
		Add: []domain.WifiNetwork{{SSID: "Warehouse-2", Pass: "s3cret", DHCP: true}}, Del: []any{"OldNet", float64(2)}}}
	if _, err := s.Push(context.Background(), admin, "S1", req); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(repo.Rows[0].Wifi), `"pass":"s3cret"`) || !strings.Contains(string(repo.Rows[0].Wifi), `"pass":"enc:s3cret"`) {
		t.Errorf("password must be encrypted in storage: %s", repo.Rows[0].Wifi)
	}
	if !strings.Contains(pub.Sent[0].Body, `"pass":"s3cret"`) {
		t.Errorf("device needs the plaintext password: %s", pub.Sent[0].Body)
	}
}

func TestPushWifiValidation(t *testing.T) {
	s, _, _ := setup(`{}`)
	bad := []domain.WifiChange{
		{Add: []domain.WifiNetwork{{SSID: "", DHCP: true}}},
		{Add: []domain.WifiNetwork{{SSID: "a", DHCP: false}}}, // static needs ip/gw/subnet/dns
		{Add: []domain.WifiNetwork{{SSID: "a", DHCP: true, Slot: ptr(6)}}},
		{Del: []any{9.0}},
		{},
	}
	for i, w := range bad {
		w := w
		if _, err := s.Push(context.Background(), admin, "S1", domain.ConfigRequest{Wifi: &w}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("case %d: want ErrInvalid got %v", i, err)
		}
	}
}

func ptr(i int) *int { return &i }

func TestPushAuthorization(t *testing.T) {
	s, pub, _ := setup(`{}`)
	req := domain.ConfigRequest{Config: map[string]any{"upload_period_s": 600}}
	viewer := domain.Principal{TenantID: "t1", DepartmentIDs: []string{"d1"}, Role: "viewer"}
	if _, err := s.Push(context.Background(), viewer, "S1", req); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("non-admin: %v", err)
	}
	otherTenant := domain.Principal{TenantID: "t2", Role: domain.RoleAdmin}
	if _, err := s.Push(context.Background(), otherTenant, "S1", req); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("other tenant must not even see the device: %v", err)
	}
	if len(pub.Sent) != 0 {
		t.Error("nothing may be published on failed authorization")
	}
}

func TestPushCarriesPendingChangesIntoNextRev(t *testing.T) {
	s, pub, repo := setup(`{}`)
	ctx := context.Background()
	push := func(req domain.ConfigRequest) {
		t.Helper()
		if _, err := s.Push(ctx, admin, "S1", req); err != nil {
			t.Fatal(err)
		}
	}
	push(domain.ConfigRequest{Config: map[string]any{"upload_period_s": 600, "temp_adj_c100": -50}})
	push(domain.ConfigRequest{Wifi: &domain.WifiChange{
		Add: []domain.WifiNetwork{{SSID: "A", Pass: "pass-a", DHCP: true}, {SSID: "B", Pass: "old", DHCP: true}},
		Del: []any{"Gone", float64(2)}}})
	push(domain.ConfigRequest{
		Config: map[string]any{"upload_period_s": 300},
		Wifi: &domain.WifiChange{
			Add: []domain.WifiNetwork{{SSID: "B", Pass: "new", DHCP: true}, {SSID: "Gone", Pass: "back", DHCP: true}},
			Del: []any{"A"}}})

	want := `{"config":{"temp_adj_c100":-50,"upload_period_s":300},"rev":3,` +
		`"wifi":{"add":[{"ssid":"B","pass":"new","dhcp":true},{"ssid":"Gone","pass":"back","dhcp":true}],"del":[2,"A"]}}`
	if got := pub.Sent[2].Body; got != want {
		t.Errorf("retained document\n got %s\nwant %s", got, want)
	}
	if strings.Contains(string(repo.Rows[2].Wifi), `"pass":"new"`) {
		t.Errorf("password must stay encrypted in storage: %s", repo.Rows[2].Wifi)
	}
	if repo.Rows[0].State != domain.ConfigSuperseded || repo.Rows[1].State != domain.ConfigSuperseded ||
		repo.Rows[2].State != domain.ConfigPending {
		t.Errorf("states: %s %s %s", repo.Rows[0].State, repo.Rows[1].State, repo.Rows[2].State)
	}
}

func TestPushDoesNotRepeatAnsweredRev(t *testing.T) {
	s, pub, repo := setup(`{}`)
	ctx := context.Background()
	if _, err := s.Push(ctx, admin, "S1", domain.ConfigRequest{Config: map[string]any{"upload_period_s": 600}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.ApplyState(ctx, "S1", domain.ConfigState{Rev: 1, State: domain.ConfigOK}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Push(ctx, admin, "S1", domain.ConfigRequest{Config: map[string]any{"temp_adj_c100": -50}}); err != nil {
		t.Fatal(err)
	}
	if want := `{"config":{"temp_adj_c100":-50},"rev":2}`; pub.Sent[1].Body != want {
		t.Errorf("got %s", pub.Sent[1].Body)
	}
	if repo.Rows[0].State != domain.ConfigOK {
		t.Errorf("answered rev must keep its state: %s", repo.Rows[0].State)
	}
}
