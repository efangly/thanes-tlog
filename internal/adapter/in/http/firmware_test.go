package http_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	httpin "foam/internal/adapter/in/http"
)

func TestLatestFirmwarePerDevice(t *testing.T) {
	s, _ := newServer(t)
	add := func(file, version, sn string) {
		body := `{"filename":"` + file + `","version":"` + version + `","sn":"` + sn + `"}`
		if code, out := do(t, s, "POST", "/api/v1/firmwares", "super1", body); code != 201 {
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

func upload(t *testing.T, s *httpin.Server, token, filename, version, data string) (int, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("file", filename)
	_, _ = part.Write([]byte(data))
	_ = w.WriteField("version", version)
	_ = w.Close()
	req := httptest.NewRequest("POST", "/api/v1/firmwares/upload", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.App().Test(req, fiber.TestConfig{Timeout: 5 * time.Second, FailOnTimeout: true})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestUploadAndDeleteFirmware(t *testing.T) {
	s, pub := newServer(t)

	if code, _ := upload(t, s, "admin1", "a.bin", "1", "abc"); code != 403 {
		t.Errorf("admin upload: %d", code)
	}
	if code, _ := do(t, s, "POST", "/api/v1/firmwares", "admin1", `{"filename":"a.bin","version":"1"}`); code != 403 {
		t.Errorf("admin register: %d", code)
	}
	for _, bad := range [][3]string{{"a.txt", "1", "abc"}, {"a b.bin", "1", "abc"}, {"a.bin", "", "abc"}, {"a.bin", "1", ""}} {
		if code, out := upload(t, s, "super1", bad[0], bad[1], bad[2]); code != 400 {
			t.Errorf("upload %q: %d %s", bad, code, out)
		}
	}

	code, out := upload(t, s, "super1", "a.bin", "1.0.0", "abc")
	if code != 201 {
		t.Fatalf("upload: %d %s", code, out)
	}
	var f struct {
		ID     int
		SHA256 string
		URL    string
	}
	_ = json.Unmarshal([]byte(out), &f)
	if f.SHA256 != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" || f.URL != "https://files.test/fw/a.bin" {
		t.Errorf("uploaded: %s", out)
	}
	if code, _ := upload(t, s, "super1", "a.bin", "1.0.1", "other"); code != 409 {
		t.Errorf("same name again: %d", code)
	}

	path := "/api/v1/firmwares/" + strconv.Itoa(f.ID)
	if code, _ := do(t, s, "DELETE", path, "admin1", ""); code != 403 {
		t.Errorf("admin delete: %d", code)
	}
	if code, out := do(t, s, "POST", "/api/v1/devices/A1/ota", "admin1", `{"firmware_id":`+strconv.Itoa(f.ID)+`}`); code != 202 {
		t.Fatalf("ota: %d %s", code, out)
	}
	if code, out := do(t, s, "DELETE", path, "super1", ""); code != 409 || !strings.Contains(out, "A1") {
		t.Errorf("delete during OTA: %d %s", code, out)
	}

	// Another file replaces the job, so the first one is free to go.
	if code, out := upload(t, s, "super1", "b.bin", "2.0.0", "def"); code != 201 {
		t.Fatalf("upload b: %d %s", code, out)
	}
	do(t, s, "POST", "/api/v1/devices/A1/ota", "admin1", `{"firmware_id":2}`)
	sent := len(pub.Sent)
	if code, out := do(t, s, "DELETE", path, "super1", ""); code != 204 {
		t.Fatalf("delete: %d %s", code, out)
	}
	if len(pub.Sent) != sent {
		t.Errorf("delete of an unused file published: %v", pub.Sent[sent:])
	}
	if code, _ := do(t, s, "DELETE", path, "super1", ""); code != 404 {
		t.Errorf("delete again: %d", code)
	}
	// The name is free again, which proves the file went too.
	if code, out := upload(t, s, "super1", "a.bin", "1.0.2", "abc"); code != 201 {
		t.Errorf("reupload: %d %s", code, out)
	}
}
