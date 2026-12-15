package mqtt

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func TestParseTopic(t *testing.T) {
	cases := []struct {
		topic string
		sn    string
		kind  Kind
		ok    bool
	}{
		{"mcold/mCDV1-L0169-1069-002/rec", "mCDV1-L0169-1069-002", KindRec, true},
		{"mcold/S1/status", "S1", KindStatus, true},
		{"mcold/S1/online", "S1", KindOnline, true},
		{"mcold/S1/settings", "S1", KindSettings, true},
		{"mcold/S1/ota/state", "S1", KindOTAState, true},
		{"mcold/S1/config/state", "S1", KindConfigState, true},
		{"mcold/v1/S1/ack", "", "", false},    // server -> device, never ingested
		{"mcold/v1/S1/config", "", "", false}, // same
		{"mcold/S1/unknown", "", "", false},
		{"mcold/S1", "", "", false},
		{"other/S1/rec", "", "", false},
		{"mcold//rec", "", "", false},
	}
	for _, c := range cases {
		sn, k, ok := ParseTopic(c.topic)
		if sn != c.sn || k != c.kind || ok != c.ok {
			t.Errorf("%q: got (%q,%q,%v) want (%q,%q,%v)", c.topic, sn, k, ok, c.sn, c.kind, c.ok)
		}
	}
}

const recSample = `{"sn":"S1","trip_id":"95518e06-1b3b-494f-b4c5-284ae94f5424","trip_date":"20261007","trip_number":2,
"part":1,"parts":1,"from":0,"to":1,"last":true,"rows":[
{"trip_id":"x","seq":0,"timestamp":1791000000,"event":"TRIP_START","temp":4.2,"tempmin":2,"tempmax":8,"alarm":"","timeok":true,"gnssstate":"fix","latitude":13.7,"longitude":100.5,"motion":0,"battery":88,"internet":"online"},
{"seq":1,"timestamp":null,"event":"SAMPLE","temp":null,"tempmin":2,"tempmax":8,"alarm":"HIGH|BATTERY","timeok":false,"gnssstate":"none","latitude":null,"longitude":null,"motion":3,"battery":null,"internet":"offline","boot":4,"up_s":120}]}`

func TestParseRec(t *testing.T) {
	c, err := ParseRec("S1", []byte(recSample))
	if err != nil {
		t.Fatal(err)
	}
	if c.TripID == "" || c.To != 1 || !c.Last || len(c.Rows) != 2 {
		t.Fatalf("bad chunk: %+v", c)
	}
	if !c.Rows[0].TimeOK || c.Rows[0].TS.Unix() != 1791000000 || *c.Rows[0].Temp != 4.2 {
		t.Errorf("row0: %+v", c.Rows[0])
	}
	r1 := c.Rows[1]
	if r1.TimeOK || !r1.TS.IsZero() || r1.Temp != nil || r1.Boot == nil || *r1.Boot != 4 || !r1.HasAlarm("BATTERY") {
		t.Errorf("row1: %+v", r1)
	}
}

func TestParseRecRejects(t *testing.T) {
	for name, body := range map[string]string{
		"sn mismatch": `{"sn":"OTHER","trip_id":"t","rows":[{"seq":0}]}`,
		"no trip id":  `{"rows":[{"seq":0}]}`,
		"no rows":     `{"trip_id":"t","rows":[]}`,
		"bad json":    `{`,
	} {
		if _, err := ParseRec("S1", []byte(body)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestParseStatusAndOthers(t *testing.T) {
	st, err := ParseStatus([]byte(`{"time":{"utc":1791000000},"temp":{"ok":true,"c":5.5},"trip":{"active":true},"fw":{"ver":"0.7.0"}}`))
	if err != nil || !st.TripActive || st.FwVer != "0.7.0" || *st.TempC != 5.5 || len(st.Raw) == 0 {
		t.Errorf("status: %+v %v", st, err)
	}
	for in, want := range map[string]bool{"1": true, "0": false, `"1"`: true, " 0\n": false} {
		if got, err := ParseOnline([]byte(in)); err != nil || got != want {
			t.Errorf("online %q: %v %v", in, got, err)
		}
	}
	if _, err := ParseOnline([]byte("yes")); err == nil {
		t.Error("online garbage should fail")
	}
	cs, err := ParseConfigState([]byte(`{"rev":3,"applied":["a"],"errors":{},"state":"ok"}`))
	if err != nil || cs.Rev != 3 || cs.State != "ok" {
		t.Errorf("config/state: %+v %v", cs, err)
	}
	os, err := ParseOTAState([]byte(`{"ver":"0.7.1","state":"downloading","pct":40}`))
	if err != nil || os.Pct != 40 {
		t.Errorf("ota/state: %+v %v", os, err)
	}
	_, rev, err := ParseSettings([]byte(`{"server_rev":7,"config":{}}`))
	if err != nil || rev != 7 {
		t.Errorf("settings rev: %d %v", rev, err)
	}
}

func TestHandleRecoversFromPanic(t *testing.T) {
	var out bytes.Buffer
	s := NewSubscriber(slog.New(slog.NewTextHandler(&out, nil)), 1) // unbound: ingest is nil
	s.handle(context.Background(), job{topic: "mcold/S1/online", payload: []byte("1")})
	if !strings.Contains(out.String(), "panic while handling message") {
		t.Fatalf("panic not logged: %q", out.String())
	}
}
