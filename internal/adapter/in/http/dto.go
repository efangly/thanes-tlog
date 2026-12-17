package http

import (
	"encoding/json"
	"time"

	"foam/internal/domain"
)

type deviceDTO struct {
	SN           string          `json:"sn"`
	TenantID     string          `json:"tenant_id"`
	DepartmentID string          `json:"department_id"`
	Name         string          `json:"name"`
	Location     string          `json:"location"`
	FwVer        string          `json:"fw_ver"`
	Online       bool            `json:"online"`
	LastOnlineAt *time.Time      `json:"last_online_at"`
	LastSeenAt   *time.Time      `json:"last_seen_at"`
	LastStatus   json.RawMessage `json:"last_status,omitempty"`
	ServerRev    int             `json:"server_rev"`
	CreatedAt    time.Time       `json:"created_at"`
}

func toDeviceDTO(d domain.Device) deviceDTO {
	return deviceDTO{SN: d.SN, TenantID: d.TenantID, DepartmentID: d.DepartmentID, Name: d.Name,
		Location: d.Location, FwVer: d.FwVer, Online: d.Online, LastOnlineAt: d.LastOnlineAt,
		LastSeenAt: d.LastSeenAt, LastStatus: d.LastStatus, ServerRev: d.ServerRev, CreatedAt: d.CreatedAt}
}

type tripDTO struct {
	TripID     string     `json:"trip_id"`
	SN         string     `json:"sn"`
	TripDate   string     `json:"trip_date"`
	TripNumber int        `json:"trip_number"`
	Complete   bool       `json:"complete"`
	AckedUpto  int        `json:"acked_upto"`
	LastSeq    int        `json:"last_seq"`
	StartedAt  *time.Time `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at"`
	MinTemp    *float64   `json:"min_temp"`
	MaxTemp    *float64   `json:"max_temp"`
	Alarms     int        `json:"alarms"`
	CreatedAt  time.Time  `json:"created_at"`
}

func toTripDTO(t domain.Trip) tripDTO {
	return tripDTO{TripID: t.TripID, SN: t.SN, TripDate: t.TripDate, TripNumber: t.TripNumber,
		Complete: t.Complete, AckedUpto: t.AckedUpto, LastSeq: t.LastSeq, StartedAt: t.StartedAt,
		EndedAt: t.EndedAt, MinTemp: t.MinTemp, MaxTemp: t.MaxTemp, Alarms: t.Alarms, CreatedAt: t.CreatedAt}
}

type recordDTO struct {
	TripID    string     `json:"trip_id"`
	SN        string     `json:"sn"`
	Seq       int        `json:"seq"`
	Timestamp *time.Time `json:"timestamp"` // null when the device clock was unknown
	TimeOK    bool       `json:"timeok"`
	Event     string     `json:"event"`
	Temp      *float64   `json:"temp"`
	TempMin   *float64   `json:"tempmin"`
	TempMax   *float64   `json:"tempmax"`
	Alarm     string     `json:"alarm"`
	GnssState string     `json:"gnssstate"`
	Latitude  *float64   `json:"latitude"`
	Longitude *float64   `json:"longitude"`
	Motion    int        `json:"motion"`
	Battery   *float64   `json:"battery"`
	Internet  string     `json:"internet"`
	Boot      *int       `json:"boot,omitempty"`
	UpS       *int       `json:"up_s,omitempty"`
}

func toRecordDTO(r domain.Record) recordDTO {
	d := recordDTO{TripID: r.TripID, SN: r.SN, Seq: r.Seq, TimeOK: r.TimeOK, Event: r.Event, Temp: r.Temp,
		TempMin: r.TempMin, TempMax: r.TempMax, Alarm: r.Alarm, GnssState: r.GnssState, Latitude: r.Latitude,
		Longitude: r.Longitude, Motion: r.Motion, Battery: r.Battery, Internet: r.Internet, Boot: r.Boot, UpS: r.UpS}
	if r.TimeOK {
		ts := r.TS
		d.Timestamp = &ts
	}
	return d
}

type configDTO struct {
	Rev       int                `json:"rev"`
	SN        string             `json:"sn"`
	State     string             `json:"state"`
	Config    json.RawMessage    `json:"config,omitempty"`
	Wifi      *domain.WifiChange `json:"wifi,omitempty"`
	OTABase   string             `json:"ota_base,omitempty"`
	Errors    json.RawMessage    `json:"errors,omitempty"`
	Applied   json.RawMessage    `json:"applied,omitempty"`
	CreatedBy string             `json:"created_by"`
	CreatedAt time.Time          `json:"created_at"`
	AppliedAt *time.Time         `json:"applied_at"`
}

// toConfigDTO never returns Wi-Fi passwords.
func toConfigDTO(c domain.DeviceConfig) configDTO {
	d := configDTO{Rev: c.Rev, SN: c.SN, State: c.State, Config: c.Config, OTABase: c.OTABase, Errors: c.Errors,
		Applied: c.Applied, CreatedBy: c.CreatedBy, CreatedAt: c.CreatedAt, AppliedAt: c.AppliedAt}
	if len(c.Wifi) > 0 {
		var w domain.WifiChange
		if json.Unmarshal(c.Wifi, &w) == nil {
			for i := range w.Add {
				w.Add[i].Pass = ""
			}
			d.Wifi = &w
		}
	}
	return d
}

type firmwareDTO struct {
	ID         uint      `json:"id"`
	Filename   string    `json:"filename"`
	Version    string    `json:"version"`
	SHA256     string    `json:"sha256"`
	UploadedAt time.Time `json:"uploaded_at"`
	SN         string    `json:"sn,omitempty"` // set on a hotfix
	Retired    bool      `json:"retired,omitempty"`
	URL        string    `json:"url,omitempty"`
}

func toFirmwareDTO(f domain.Firmware) firmwareDTO {
	return firmwareDTO{ID: f.ID, Filename: f.Filename, Version: f.Version, SHA256: f.SHA256,
		UploadedAt: f.UploadedAt, SN: f.SN, Retired: f.Retired, URL: f.URL}
}

type otaDTO struct {
	SN         string    `json:"sn"`
	FirmwareID uint      `json:"firmware_id"`
	Filename   string    `json:"filename"`
	Version    string    `json:"version"`
	State      string    `json:"state"`
	Pct        int       `json:"pct"`
	Reason     string    `json:"reason,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func toOTADTO(j domain.OTAJob) otaDTO {
	return otaDTO{SN: j.SN, FirmwareID: j.FirmwareID, Filename: j.Filename, Version: j.Version,
		State: j.State, Pct: j.Pct, Reason: j.Reason, UpdatedAt: j.UpdatedAt}
}

func mapSlice[T, U any](in []T, f func(T) U) []U {
	out := make([]U, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}
