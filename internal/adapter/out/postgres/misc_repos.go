package postgres

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"foam/internal/domain"
	"foam/internal/port"
)

// ---- status log ----

type StatusRepo struct{ db *gorm.DB }

func NewStatusRepo(db *gorm.DB) *StatusRepo { return &StatusRepo{db: db} }

var _ port.StatusRepo = (*StatusRepo)(nil)

func (r *StatusRepo) Append(ctx context.Context, sn string, at time.Time, payload json.RawMessage) error {
	return r.db.WithContext(ctx).Create(&statusLogModel{SN: sn, TS: at, Payload: payload}).Error
}

// ---- config ----

type ConfigRepo struct{ db *gorm.DB }

func NewConfigRepo(db *gorm.DB) *ConfigRepo { return &ConfigRepo{db: db} }

var _ port.ConfigRepo = (*ConfigRepo)(nil)

func toConfig(m configModel) domain.DeviceConfig {
	return domain.DeviceConfig{ID: m.ID, SN: m.SN, Rev: m.Rev, Config: m.Config, Wifi: m.Wifi,
		OTABase: m.OTABase, State: m.State, Errors: m.Errors, Applied: m.Applied,
		CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt, AppliedAt: m.AppliedAt}
}

// Create allocates max(rev)+1 per device. The device row is locked so two
// concurrent pushes can't get the same rev.
func (r *ConfigRepo) Create(ctx context.Context, c *domain.DeviceConfig, merge func(domain.DeviceConfig) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dev deviceModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&dev, "sn = ?", c.SN).Error; err != nil {
			return mapErr(err, domain.ErrNotFound, domain.ErrConflict)
		}
		var maxRev int
		if err := tx.Model(&configModel{}).Where("sn = ?", c.SN).
			Select("COALESCE(MAX(rev), 0)").Scan(&maxRev).Error; err != nil {
			return err
		}
		// Never go below the rev the device reports as applied.
		if dev.ServerRev > maxRev {
			maxRev = dev.ServerRev
		}
		var latest []configModel
		if err := tx.Where("sn = ?", c.SN).Order("rev DESC").Limit(1).Find(&latest).Error; err != nil {
			return err
		}
		if len(latest) == 1 && latest[0].State == domain.ConfigPending {
			if err := merge(toConfig(latest[0])); err != nil {
				return err
			}
			if err := tx.Model(&latest[0]).Update("state", domain.ConfigSuperseded).Error; err != nil {
				return err
			}
		}
		m := configModel{SN: c.SN, Rev: maxRev + 1, Config: c.Config, Wifi: c.Wifi, OTABase: c.OTABase,
			State: c.State, CreatedBy: c.CreatedBy, CreatedAt: c.CreatedAt}
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		c.ID, c.Rev = m.ID, m.Rev
		return nil
	})
}

func (r *ConfigRepo) List(ctx context.Context, sn string, limit int) ([]domain.DeviceConfig, error) {
	var ms []configModel
	if err := r.db.WithContext(ctx).Where("sn = ?", sn).Order("rev DESC").Limit(limit).Find(&ms).Error; err != nil {
		return nil, err
	}
	out := make([]domain.DeviceConfig, len(ms))
	for i, m := range ms {
		out[i] = toConfig(m)
	}
	return out, nil
}

func (r *ConfigRepo) ApplyState(ctx context.Context, sn string, st domain.ConfigState, at time.Time) error {
	state := st.State
	switch state {
	case domain.ConfigOK, domain.ConfigPartial, domain.ConfigRefused:
	default:
		state = domain.ConfigRefused
	}
	// Unknown rev (e.g. config set by app/USB) updates nothing; that is fine.
	return r.db.WithContext(ctx).Model(&configModel{}).Where("sn = ? AND rev = ?", sn, st.Rev).
		Updates(map[string]any{"state": state, "errors": nullable(st.Errors),
			"applied": nullable(st.Applied), "applied_at": at}).Error
}

func nullable(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return []byte(b)
}

// ---- firmware / OTA ----

type FirmwareRepo struct{ db *gorm.DB }

func NewFirmwareRepo(db *gorm.DB) *FirmwareRepo { return &FirmwareRepo{db: db} }

var _ port.FirmwareRepo = (*FirmwareRepo)(nil)

func (r *FirmwareRepo) CreateFirmware(ctx context.Context, f *domain.Firmware) error {
	m := firmwareModel{Filename: f.Filename, Version: f.Version, SHA256: f.SHA256, UploadedAt: f.UploadedAt, SN: f.SN}
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return mapErr(err, domain.ErrNotFound, domain.ErrConflict)
	}
	f.ID = m.ID
	return nil
}

func (r *FirmwareRepo) GetFirmware(ctx context.Context, id uint) (*domain.Firmware, error) {
	var m firmwareModel
	if err := r.db.WithContext(ctx).First(&m, id).Error; err != nil {
		return nil, mapErr(err, domain.ErrNotFound, domain.ErrConflict)
	}
	f := toFirmware(m)
	return &f, nil
}

func toFirmware(m firmwareModel) domain.Firmware {
	return domain.Firmware{ID: m.ID, Filename: m.Filename, Version: m.Version, SHA256: m.SHA256,
		UploadedAt: m.UploadedAt, SN: m.SN, Retired: m.Retired}
}

func (r *FirmwareRepo) LatestFirmware(ctx context.Context, sn string) (*domain.Firmware, error) {
	var m firmwareModel
	err := r.db.WithContext(ctx).Where("sn = ? AND NOT retired", sn).Order("id DESC").Take(&m).Error
	if err != nil {
		return nil, mapErr(err, domain.ErrNotFound, domain.ErrConflict)
	}
	f := toFirmware(m)
	return &f, nil
}

func (r *FirmwareRepo) RetireFirmwares(ctx context.Context, sn string) error {
	if sn == "" { // would retire every general release
		return domain.ErrInvalid
	}
	return r.db.WithContext(ctx).Model(&firmwareModel{}).Where("sn = ?", sn).Update("retired", true).Error
}

func (r *FirmwareRepo) ListFirmwares(ctx context.Context, limit, offset int) ([]domain.Firmware, error) {
	var ms []firmwareModel
	if err := r.db.WithContext(ctx).Order("id DESC").Limit(limit).Offset(offset).Find(&ms).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Firmware, len(ms))
	for i, m := range ms {
		out[i] = toFirmware(m)
	}
	return out, nil
}

func (r *FirmwareRepo) SaveJob(ctx context.Context, j *domain.OTAJob) error {
	m := otaJobModel{SN: j.SN, FirmwareID: j.FirmwareID, Filename: j.Filename, Version: j.Version,
		State: j.State, Pct: j.Pct, Reason: j.Reason, UpdatedAt: j.UpdatedAt}
	return r.db.WithContext(ctx).Save(&m).Error
}

func (r *FirmwareRepo) GetJob(ctx context.Context, sn string) (*domain.OTAJob, error) {
	var m otaJobModel
	if err := r.db.WithContext(ctx).First(&m, "sn = ?", sn).Error; err != nil {
		return nil, mapErr(err, domain.ErrNotFound, domain.ErrConflict)
	}
	j := toJob(m)
	return &j, nil
}

func (r *FirmwareRepo) JobsByFirmware(ctx context.Context, id uint) ([]domain.OTAJob, error) {
	var ms []otaJobModel
	if err := r.db.WithContext(ctx).Where("firmware_id = ?", id).Order("sn").Find(&ms).Error; err != nil {
		return nil, err
	}
	out := make([]domain.OTAJob, len(ms))
	for i, m := range ms {
		out[i] = toJob(m)
	}
	return out, nil
}

func (r *FirmwareRepo) DeleteFirmware(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&firmwareModel{}, id).Error
}

func toJob(m otaJobModel) domain.OTAJob {
	return domain.OTAJob{SN: m.SN, FirmwareID: m.FirmwareID, Filename: m.Filename, Version: m.Version,
		State: m.State, Pct: m.Pct, Reason: m.Reason, UpdatedAt: m.UpdatedAt}
}
