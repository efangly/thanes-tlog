package http_test

import (
	"encoding/json"
	"testing"
)

func TestLatestFirmwarePerDevice(t *testing.T) {
	s, _ := newServer(t)
	add := func(file, version, sn string) {
		body := `{"filename":"` + file + `","version":"` + version + `","sn":"` + sn + `"}`
		if code, out := do(t, s, "POST", "/api/v1/firmwares", "admin1", body); code != 201 {
			t.Fatalf("create: %d %s", code, out)
		}
	}
	latest := func(sn string) (int, string) {
		code, body := do(t, s, "GET", "/api/v1/devices/"+sn+"/firmware/latest", "", "") // no token
		var f struct{ Version string }
		_ = json.Unmarshal([]byte(body), &f)
		return code, f.Version
	}
	want := func(sn, version string) {
		t.Helper()
		if code, got := latest(sn); code != 200 || got != version {
			t.Errorf("%s: %d %q, want %q", sn, code, got, version)
		}
	}

	if code, _ := latest("A1"); code != 404 {
		t.Errorf("no firmware yet: %d", code)
	}
	add("v1.bin", "1.0.0", "")
	add("v1-a1.bin", "1.0.1-hotfix", "A1")
	add("v2.bin", "2.0.0", "")
	want("A1", "1.0.1-hotfix") // a newer general release does not replace it
	want("A2", "2.0.0")
	if code, _ := latest("NOPE"); code != 404 {
		t.Errorf("unknown device: %d", code)
	}

	// The hotfix (id 2) must not be sent to another box.
	if code, _ := do(t, s, "POST", "/api/v1/devices/A2/ota", "admin1", `{"firmware_id":2}`); code != 400 {
		t.Errorf("foreign hotfix OTA: %d", code)
	}

	path := "/api/v1/devices/A1/firmware/hotfix"
	for token, code := range map[string]int{"": 401, "viewer1": 403, "admin2": 404} {
		if got, _ := do(t, s, "DELETE", path, token, ""); got != code {
			t.Errorf("clear as %q: %d, want %d", token, got, code)
		}
	}
	if code, _ := do(t, s, "DELETE", path, "admin1", ""); code != 204 {
		t.Fatalf("clear: %d", code)
	}
	want("A1", "2.0.0")
}
