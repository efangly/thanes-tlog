// Package postgres is the GORM/Postgres(+TimescaleDB) adapter for the repo ports.
package postgres

import (
	"time"

	"gorm.io/gorm"
)

type deviceModel struct {
	SN           string `gorm:"primaryKey"`
	TenantID     string `gorm:"not null;index"`
	DepartmentID string `gorm:"not null;index"`
	Name         string
	Location     string
	FwVer        string
	Online       bool
	LastOnlineAt *time.Time
	LastSeenAt   *time.Time
	LastStatus   []byte `gorm:"type:jsonb"`
	Settings     []byte `gorm:"type:jsonb"`
	ServerRev    int
	CreatedAt    time.Time
	// Deleting is soft: the row keeps the sn bound to its tenant, so nobody else
	// can register it and read the history.
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func (deviceModel) TableName() string { return "devices" }

type tripModel struct {
	TripID     string `gorm:"primaryKey;type:uuid"`
	SN         string `gorm:"not null;index:idx_trips_sn_created,priority:1"`
	TripDate   string
	TripNumber int
	PartsTotal int
	LastSeq    int `gorm:"not null"`
	AckedUpto  int `gorm:"not null"`
	Complete   bool
	StartedAt  *time.Time
	EndedAt    *time.Time
	MinTemp    *float64
	MaxTemp    *float64
	Alarms     int
	CreatedAt  time.Time `gorm:"index:idx_trips_sn_created,priority:2,sort:desc"`
}

func (tripModel) TableName() string { return "trips" }

// recordModel is a TimescaleDB hypertable on ts. The primary key must contain
// the partition column; ts is stable per row (fallback = trip created_at when
// the device clock was unknown) so (trip_id, seq) stays idempotent.
type recordModel struct {
	TripID    string    `gorm:"primaryKey;type:uuid"`
	Seq       int       `gorm:"primaryKey"`
	TS        time.Time `gorm:"primaryKey;not null"`
	SN        string    `gorm:"not null;index:idx_records_sn_ts,priority:1"`
	TimeOK    bool
	Event     string `gorm:"index"`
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

func (recordModel) TableName() string { return "trip_records" }

type statusLogModel struct {
	SN      string    `gorm:"not null;index:idx_status_sn_ts,priority:1"`
	TS      time.Time `gorm:"not null;index:idx_status_sn_ts,priority:2,sort:desc"`
	Payload []byte    `gorm:"type:jsonb;not null"`
}

func (statusLogModel) TableName() string { return "device_status_log" }

type configModel struct {
	ID        uint   `gorm:"primaryKey"`
	SN        string `gorm:"not null;uniqueIndex:uq_config_sn_rev,priority:1"`
	Rev       int    `gorm:"not null;uniqueIndex:uq_config_sn_rev,priority:2"`
	Config    []byte `gorm:"type:jsonb"`
	Wifi      []byte `gorm:"type:jsonb"`
	OTABase   string
	State     string
	Errors    []byte `gorm:"type:jsonb"`
	Applied   []byte `gorm:"type:jsonb"`
	CreatedBy string
	CreatedAt time.Time
	AppliedAt *time.Time
}

func (configModel) TableName() string { return "device_configs" }

type firmwareModel struct {
	ID         uint   `gorm:"primaryKey"`
	Filename   string `gorm:"not null;uniqueIndex"`
	Version    string `gorm:"not null"`
	SHA256     string
	UploadedAt time.Time
	SN         string `gorm:"not null;default:'';index"`
	Retired    bool   `gorm:"not null;default:false"`
}

func (firmwareModel) TableName() string { return "firmwares" }

type otaJobModel struct {
	SN         string `gorm:"primaryKey"`
	FirmwareID uint
	Filename   string
	Version    string
	State      string
	Pct        int
	Reason     string
	UpdatedAt  time.Time
}

func (otaJobModel) TableName() string { return "ota_jobs" }
