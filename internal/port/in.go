package port

import (
	"context"
	"encoding/json"

	"foam/internal/domain"
)

// ---- driving (inbound) ports ----

// Ingest is called by the MQTT adapter with already-parsed device messages.
type Ingest interface {
	Rec(ctx context.Context, c domain.Chunk) error
	Status(ctx context.Context, sn string, s domain.Status) error
	Online(ctx context.Context, sn string, online bool) error
	Settings(ctx context.Context, sn string, raw json.RawMessage, serverRev int) error
	ConfigState(ctx context.Context, sn string, st domain.ConfigState) error
	OTAState(ctx context.Context, sn string, st domain.OTAState) error
}

type DeviceService interface {
	Register(ctx context.Context, p domain.Principal, d domain.Device) (*domain.Device, error)
	Get(ctx context.Context, p domain.Principal, sn string) (*domain.Device, error)
	List(ctx context.Context, p domain.Principal, limit, offset int) ([]domain.Device, error)
	Update(ctx context.Context, p domain.Principal, sn string, name, location, dept *string) (*domain.Device, error)
	Delete(ctx context.Context, p domain.Principal, sn string) error
}

type ConfigService interface {
	Push(ctx context.Context, p domain.Principal, sn string, req domain.ConfigRequest) (*domain.DeviceConfig, error)
	History(ctx context.Context, p domain.Principal, sn string, limit int) ([]domain.DeviceConfig, error)
}

type TripService interface {
	Trips(ctx context.Context, p domain.Principal, sn string, limit, offset int) ([]domain.Trip, error)
	Trip(ctx context.Context, p domain.Principal, tripID string) (*domain.Trip, error)
	// Upload stores a batch of a trip delivered by the mobile app (c.SN is the device).
	Upload(ctx context.Context, p domain.Principal, c domain.Chunk) (*domain.Trip, error)
	Records(ctx context.Context, p domain.Principal, q domain.RecordQuery) ([]domain.Record, error)
	Events(ctx context.Context, p domain.Principal, q domain.RecordQuery) ([]domain.Record, error)
}

type FirmwareService interface {
	Create(ctx context.Context, p domain.Principal, f domain.Firmware) (*domain.Firmware, error)
	List(ctx context.Context, p domain.Principal, limit, offset int) ([]domain.Firmware, error)
	// Upload stores the file and registers it.
	Upload(ctx context.Context, p domain.Principal, f domain.Firmware, data []byte) (*domain.Firmware, error)
	// Delete removes the firmware and its file.
	Delete(ctx context.Context, p domain.Principal, id uint) error
	// Latest is what the device should be running. It is public: no principal.
	Latest(ctx context.Context, sn string) (*domain.Firmware, error)
	// ClearHotfix puts the device back on the general releases.
	ClearHotfix(ctx context.Context, p domain.Principal, sn string) error
	StartOTA(ctx context.Context, p domain.Principal, sn string, firmwareID uint) (*domain.OTAJob, error)
	Job(ctx context.Context, p domain.Principal, sn string) (*domain.OTAJob, error)
}
