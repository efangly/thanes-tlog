package domain

import "time"

const (
	OTAPending     = "pending"
	OTADownloading = "downloading"
	OTARebooting   = "rebooting"
	OTAOK          = "ok"
	OTAFailed      = "failed"
	OTADeferred    = "deferred"
	OTARolledBack  = "rolled_back"
	OTASkipped     = "skipped"
)

// Firmware is metadata of a signed .bin already placed on the file host.
type Firmware struct {
	ID         uint
	Filename   string
	Version    string
	SHA256     string
	UploadedAt time.Time
	// SN limits the file to one device (a hotfix); "" is for every device.
	SN string
	// Retired marks a hotfix that no longer pins its device.
	Retired bool
}

// OTAJob tracks the OTA state of one device (latest job only).
type OTAJob struct {
	SN         string
	FirmwareID uint
	Filename   string
	Version    string
	State      string
	Pct        int
	Reason     string
	UpdatedAt  time.Time
}

// OTAState is the device's `ota/state` payload.
type OTAState struct {
	Ver    string
	File   string
	State  string
	Pct    int
	Reason string
}
