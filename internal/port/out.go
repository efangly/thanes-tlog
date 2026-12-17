// Package port declares the interfaces between the application core and adapters.
package port

import (
	"context"
	"encoding/json"
	"time"

	"foam/internal/domain"
)

// ---- driven (outbound) ports ----

type DeviceRepo interface {
	Create(ctx context.Context, d *domain.Device) error // ErrConflict if sn exists
	Get(ctx context.Context, sn string) (*domain.Device, error)
	List(ctx context.Context, s domain.Scope, limit, offset int) ([]domain.Device, error)
	Update(ctx context.Context, d *domain.Device) error // name, location, department only
	Delete(ctx context.Context, sn string) error
	TouchStatus(ctx context.Context, sn string, status json.RawMessage, fwVer string, at time.Time) error
	SetOnline(ctx context.Context, sn string, online bool, at time.Time) error
	SetSettings(ctx context.Context, sn string, settings json.RawMessage, serverRev int, at time.Time) error
	SetFwVer(ctx context.Context, sn, ver string) error
}

type TripRepo interface {
	// SaveChunk stores rows idempotently, advances the contiguous ack point and
	// completion state in one transaction.
	SaveChunk(ctx context.Context, c domain.Chunk) (domain.ChunkResult, error)
	GetTrip(ctx context.Context, tripID string) (*domain.Trip, error)
	ListTrips(ctx context.Context, sn string, limit, offset int) ([]domain.Trip, error)
	QueryRecords(ctx context.Context, q domain.RecordQuery) ([]domain.Record, error)
}

type StatusRepo interface {
	Append(ctx context.Context, sn string, at time.Time, payload json.RawMessage) error
}

type ConfigRepo interface {
	// Create assigns the next rev for the device (monotonic) and stores the row.
	// When the newest rev is still pending, merge is called with it before the
	// row is stored, and that rev becomes superseded — all in one transaction.
	Create(ctx context.Context, c *domain.DeviceConfig, merge func(pending domain.DeviceConfig) error) error
	List(ctx context.Context, sn string, limit int) ([]domain.DeviceConfig, error)
	ApplyState(ctx context.Context, sn string, st domain.ConfigState, at time.Time) error
}

type FirmwareRepo interface {
	CreateFirmware(ctx context.Context, f *domain.Firmware) error
	// LatestFirmware is the newest non-retired upload for exactly this sn ("" = general).
	LatestFirmware(ctx context.Context, sn string) (*domain.Firmware, error)
	// RetireFirmwares retires every hotfix of the device.
	RetireFirmwares(ctx context.Context, sn string) error
	GetFirmware(ctx context.Context, id uint) (*domain.Firmware, error)
	ListFirmwares(ctx context.Context, limit, offset int) ([]domain.Firmware, error)
	SaveJob(ctx context.Context, j *domain.OTAJob) error
	GetJob(ctx context.Context, sn string) (*domain.OTAJob, error)
	// JobsByFirmware is every device whose latest job is this firmware.
	JobsByFirmware(ctx context.Context, id uint) ([]domain.OTAJob, error)
	DeleteFirmware(ctx context.Context, id uint) error
}

// FileStore holds the firmware files, addressed by bare file name.
type FileStore interface {
	// Put stores a new file; ErrConflict if the name is taken, never overwrites.
	Put(ctx context.Context, name string, data []byte) error
	// Delete removes a file; a missing one is not an error.
	Delete(ctx context.Context, name string) error
	// URL is the public download address.
	URL(name string) string
}

// Publisher sends server -> device messages (mcold/v1/<sn>/...).
type Publisher interface {
	PublishAck(ctx context.Context, sn, tripID string, upto int) error
	PublishConfig(ctx context.Context, sn string, doc []byte) error
	// PublishFirmware sends the filename retained; "" clears the retained message.
	PublishFirmware(ctx context.Context, sn, filename string) error
}

type Event struct {
	Kind         string // status | online | alarm | config | ota
	SN           string
	TenantID     string
	DepartmentID string
	Time         time.Time
	Payload      json.RawMessage
}

type EventBus interface {
	Publish(e Event)
	// Subscribe returns a channel of events accepted by filter and a cancel func.
	Subscribe(filter func(Event) bool) (<-chan Event, func())
}

type TokenVerifier interface {
	Verify(ctx context.Context, bearer string) (*domain.Principal, error)
}

type SecretBox interface {
	Encrypt(plain string) (string, error)
	Decrypt(enc string) (string, error)
}
