package domain

import (
	"strings"
	"time"
)

// Event names emitted by the device in each record row.
const (
	EventSample     = "SAMPLE"
	EventAlarmHigh  = "ALARM_HIGH"
	EventAlarmLow   = "ALARM_LOW"
	EventAlarmProbe = "ALARM_PROBE"
	EventBatteryLow = "BATTERY_LOW"
	EventAlarmClear = "ALARM_CLEAR"
)

// AlarmEvents are the events shown by the alarm/event view by default.
var AlarmEvents = []string{
	EventAlarmHigh, EventAlarmLow, EventAlarmProbe, EventBatteryLow,
	EventAlarmClear, "ALARM_ACK", "PROBE_FAULT", "PROBE_OK", "DATA_LOST",
}

// Trip is one logging run, assembled from 20-row chunks.
type Trip struct {
	TripID     string
	SN         string
	TripDate   string
	TripNumber int
	PartsTotal int
	// LastSeq is the final seq of the trip (set from the chunk with last=true), -1 if unknown.
	LastSeq int
	// AckedUpto is the highest seq such that 0..AckedUpto are all stored (-1 if none).
	AckedUpto int
	Complete  bool
	StartedAt *time.Time
	EndedAt   *time.Time
	MinTemp   *float64
	MaxTemp   *float64
	Alarms    int
	CreatedAt time.Time
}

// Record is one log row (sample or event). Key is (TripID, Seq).
type Record struct {
	TripID    string
	SN        string
	Seq       int
	TS        time.Time // zero when the device did not know the time (TimeOK=false)
	TimeOK    bool
	Event     string
	Temp      *float64
	TempMin   *float64
	TempMax   *float64
	Alarm     string
	GnssState string
	Latitude  *float64
	Longitude *float64
	Motion    int
	Battery   *float64
	Internet  string
	Boot      *int
	UpS       *int
}

// Chunk is one `rec` message.
type Chunk struct {
	SN         string
	TripID     string
	TripDate   string
	TripNumber int
	Part       int
	Parts      int
	From, To   int
	Last       bool
	Rows       []Record
}

// ChunkResult is what storing a chunk produced.
type ChunkResult struct {
	Upto     int // contiguous stored upto (-1 = nothing contiguous from 0)
	Complete bool
}

// ContiguousUpto walks sorted seqs that are greater than `from` and returns the
// highest seq reachable without a gap, starting after `from`.
func ContiguousUpto(from int, seqs []int) int {
	upto := from
	for _, s := range seqs {
		switch {
		case s <= upto:
			continue
		case s == upto+1:
			upto = s
		default:
			return upto
		}
	}
	return upto
}

// HasAlarm reports whether a record's alarm string contains the given alarm.
func (r Record) HasAlarm(a string) bool {
	for _, p := range strings.Split(r.Alarm, "|") {
		if p == a {
			return true
		}
	}
	return false
}

// RecordQuery filters records for the temp/event views.
type RecordQuery struct {
	SN     string
	TripID string
	From   *time.Time
	To     *time.Time
	Events []string
	Limit  int
	Offset int
}
