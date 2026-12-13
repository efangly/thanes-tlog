package mqtt

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"foam/internal/domain"
)

type recRow struct {
	Seq       int      `json:"seq"`
	Timestamp *int64   `json:"timestamp"`
	Event     string   `json:"event"`
	Temp      *float64 `json:"temp"`
	TempMin   *float64 `json:"tempmin"`
	TempMax   *float64 `json:"tempmax"`
	Alarm     string   `json:"alarm"`
	TimeOK    bool     `json:"timeok"`
	GnssState string   `json:"gnssstate"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Motion    int      `json:"motion"`
	Battery   *float64 `json:"battery"`
	Internet  string   `json:"internet"`
	Boot      *int     `json:"boot"`
	UpS       *int     `json:"up_s"`
}

type recMsg struct {
	SN         string   `json:"sn"`
	TripID     string   `json:"trip_id"`
	TripDate   string   `json:"trip_date"`
	TripNumber int      `json:"trip_number"`
	Part       int      `json:"part"`
	Parts      int      `json:"parts"`
	From       int      `json:"from"`
	To         int      `json:"to"`
	Last       bool     `json:"last"`
	Rows       []recRow `json:"rows"`
}

// ParseRec decodes a `rec` chunk. The topic's sn is authoritative; a mismatching
// sn in the body is rejected.
func ParseRec(topicSN string, payload []byte) (domain.Chunk, error) {
	var m recMsg
	if err := json.Unmarshal(payload, &m); err != nil {
		return domain.Chunk{}, fmt.Errorf("rec json: %w", err)
	}
	if m.SN != "" && m.SN != topicSN {
		return domain.Chunk{}, fmt.Errorf("rec sn %q does not match topic %q", m.SN, topicSN)
	}
	if m.TripID == "" {
		return domain.Chunk{}, errors.New("rec: trip_id missing")
	}
	if len(m.Rows) == 0 {
		return domain.Chunk{}, errors.New("rec: no rows")
	}
	c := domain.Chunk{SN: topicSN, TripID: m.TripID, TripDate: m.TripDate, TripNumber: m.TripNumber,
		Part: m.Part, Parts: m.Parts, From: m.From, To: m.To, Last: m.Last}
	for _, r := range m.Rows {
		if r.Seq < 0 {
			return domain.Chunk{}, errors.New("rec: negative seq")
		}
		rec := domain.Record{Seq: r.Seq, TimeOK: r.TimeOK && r.Timestamp != nil, Event: r.Event,
			Temp: r.Temp, TempMin: r.TempMin, TempMax: r.TempMax, Alarm: r.Alarm, GnssState: r.GnssState,
			Latitude: r.Latitude, Longitude: r.Longitude, Motion: r.Motion, Battery: r.Battery,
			Internet: r.Internet, Boot: r.Boot, UpS: r.UpS}
		if rec.TimeOK {
			rec.TS = time.Unix(*r.Timestamp, 0).UTC()
		}
		c.Rows = append(c.Rows, rec)
	}
	return c, nil
}

// ParseStatus keeps the raw JSON and extracts the fields the backend uses.
func ParseStatus(payload []byte) (domain.Status, error) {
	var m struct {
		Time struct {
			UTC *int64 `json:"utc"`
		} `json:"time"`
		Temp struct {
			OK bool     `json:"ok"`
			C  *float64 `json:"c"`
		} `json:"temp"`
		Trip struct {
			Active bool `json:"active"`
		} `json:"trip"`
		Fw struct {
			Ver string `json:"ver"`
		} `json:"fw"`
	}
	if err := json.Unmarshal(payload, &m); err != nil {
		return domain.Status{}, fmt.Errorf("status json: %w", err)
	}
	return domain.Status{Raw: append(json.RawMessage(nil), payload...), UTC: m.Time.UTC, TempOK: m.Temp.OK,
		TempC: m.Temp.C, TripActive: m.Trip.Active, FwVer: m.Fw.Ver}, nil
}

// ParseOnline: "1" connected, "0" ended/dropped.
func ParseOnline(payload []byte) (bool, error) {
	switch strings.Trim(strings.TrimSpace(string(payload)), `"`) {
	case "1":
		return true, nil
	case "0":
		return false, nil
	}
	return false, fmt.Errorf("online payload %q", payload)
}

func ParseSettings(payload []byte) (json.RawMessage, int, error) {
	var m struct {
		ServerRev int `json:"server_rev"`
	}
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil, 0, fmt.Errorf("settings json: %w", err)
	}
	return append(json.RawMessage(nil), payload...), m.ServerRev, nil
}

func ParseConfigState(payload []byte) (domain.ConfigState, error) {
	var m struct {
		Rev     int             `json:"rev"`
		Applied json.RawMessage `json:"applied"`
		Errors  json.RawMessage `json:"errors"`
		State   string          `json:"state"`
	}
	if err := json.Unmarshal(payload, &m); err != nil {
		return domain.ConfigState{}, fmt.Errorf("config/state json: %w", err)
	}
	return domain.ConfigState{Rev: m.Rev, Applied: m.Applied, Errors: m.Errors, State: m.State}, nil
}

func ParseOTAState(payload []byte) (domain.OTAState, error) {
	var m struct {
		Ver    string `json:"ver"`
		File   string `json:"file"`
		State  string `json:"state"`
		Pct    int    `json:"pct"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(payload, &m); err != nil {
		return domain.OTAState{}, fmt.Errorf("ota/state json: %w", err)
	}
	return domain.OTAState{Ver: m.Ver, File: m.File, State: m.State, Pct: m.Pct, Reason: m.Reason}, nil
}
