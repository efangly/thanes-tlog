package http_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const csvHead = "trip_id,trip_date,trip_number,seq,sn,timestamp,utc,event,temp,tempmin,tempmax,alarm,timeok,gnssstate,latitude,longitude,motion,battery,internet,detail"

const tripID = "95518e06-1b3b-494f-b4c5-284ae94f5424"

func csvRow(sn string, seq int, event string) string {
	return fmt.Sprintf("%s,20261216,2,%d,%s,07:00:00 16/12/2026,%d,%s,4.25,2.0,8.0,,1,none,,,0,97,offline,", tripID, seq, sn, 1797379200+seq*300, event)
}

func csvFile(rows ...string) string {
	return strings.Join(append([]string{csvHead}, rows...), "\r\n") + "\r\n"
}

func TestUploadTrip(t *testing.T) {
	s, pub := newServer(t)
	path := "/api/v1/devices/A1/trips/upload"
	file := csvFile(csvRow("A1", 0, "TRIP_START"), csvRow("A1", 1, "SAMPLE"), csvRow("A1", 2, "TRIP_STOP"))

	// Twice: the second is a no-op. A department user may upload.
	for range 2 {
		code, body := do(t, s, "POST", path, "viewer1", file)
		if code != 200 {
			t.Fatalf("upload: %d %s", code, body)
		}
		var trip map[string]any
		_ = json.Unmarshal([]byte(body), &trip)
		if trip["complete"] != true || trip["last_seq"] != float64(2) || trip["trip_number"] != float64(2) {
			t.Fatalf("trip: %s", body)
		}
	}
	_, body := do(t, s, "GET", "/api/v1/trips/"+tripID+"/records", "viewer1", "")
	var rows []map[string]any
	_ = json.Unmarshal([]byte(body), &rows)
	if len(rows) != 3 || rows[1]["temp"] != 4.25 || rows[1]["latitude"] != nil {
		t.Fatalf("records: %s", body)
	}
	if len(pub.Sent) != 0 {
		t.Errorf("no ACK to the broker, got %v", pub.Sent)
	}

	// The same trip id must not move to another device.
	other := csvFile(csvRow("A2", 0, "TRIP_START"), csvRow("A2", 1, "TRIP_STOP"))
	if code, _ := do(t, s, "POST", "/api/v1/devices/A2/trips/upload", "admin1", other); code != 409 {
		t.Errorf("foreign trip_id: %d", code)
	}
}

func TestUploadTripInBatches(t *testing.T) {
	s, _ := newServer(t)
	send := func(rows ...string) map[string]any {
		code, body := do(t, s, "POST", "/api/v1/devices/A1/trips/upload", "viewer1", csvFile(rows...))
		if code != 200 {
			t.Fatalf("upload: %d %s", code, body)
		}
		var trip map[string]any
		_ = json.Unmarshal([]byte(body), &trip)
		return trip
	}
	first := send(csvRow("A1", 0, "TRIP_START"), csvRow("A1", 1, "SAMPLE"))
	if first["complete"] != false || first["acked_upto"] != float64(1) || first["last_seq"] != float64(-1) {
		t.Fatalf("first batch: %v", first)
	}
	last := send(csvRow("A1", 2, "SAMPLE"), csvRow("A1", 3, "TRIP_STOP"))
	if last["complete"] != true || last["acked_upto"] != float64(3) || last["last_seq"] != float64(3) {
		t.Fatalf("last batch: %v", last)
	}
}

func TestUploadTripRejects(t *testing.T) {
	s, _ := newServer(t)
	good := csvFile(csvRow("A1", 0, "TRIP_START"), csvRow("A1", 1, "TRIP_STOP"))
	cases := []struct {
		name, sn, token, body string
		code                  int
	}{
		{"out of scope", "A2", "viewer1", csvFile(csvRow("A2", 0, "TRIP_START"), csvRow("A2", 1, "TRIP_STOP")), 404},
		{"foreign device", "A1", "admin2", good, 404},
		{"gap", "A1", "admin1", csvFile(csvRow("A1", 0, "TRIP_START"), csvRow("A1", 2, "TRIP_STOP")), 400},
		{"row 0 is not the start", "A1", "admin1", csvFile(csvRow("A1", 0, "SAMPLE")), 400},
		{"rows after stop", "A1", "admin1", csvFile(csvRow("A1", 1, "TRIP_STOP"), csvRow("A1", 2, "SAMPLE")), 400},
		{"header only", "A1", "admin1", csvFile(), 400},
		{"not csv", "A1", "admin1", "{}", 400},
		{"other sn", "A2", "admin1", good, 400},
	}
	for _, c := range cases {
		if code, body := do(t, s, "POST", "/api/v1/devices/"+c.sn+"/trips/upload", c.token, c.body); code != c.code {
			t.Errorf("%s: %d %s", c.name, code, body)
		}
	}
}
