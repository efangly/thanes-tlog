package postgres

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"foam/internal/domain"
	"foam/internal/port"
)

type DeviceRepo struct{ db *gorm.DB }

func NewDeviceRepo(db *gorm.DB) *DeviceRepo { return &DeviceRepo{db: db} }

var _ port.DeviceRepo = (*DeviceRepo)(nil)

func toDevice(m deviceModel) *domain.Device {
	return &domain.Device{SN: m.SN, TenantID: m.TenantID, DepartmentID: m.DepartmentID, Name: m.Name,
		Location: m.Location, FwVer: m.FwVer, Online: m.Online, LastOnlineAt: m.LastOnlineAt,
		LastSeenAt: m.LastSeenAt, LastStatus: m.LastStatus, Settings: m.Settings,
		ServerRev: m.ServerRev, CreatedAt: m.CreatedAt}
}

// Create registers a device. A deleted sn can only be restored by the tenant
// that owned it; for anyone else it stays a conflict.
func (r *DeviceRepo) Create(ctx context.Context, d *domain.Device) error {
	res := r.db.WithContext(ctx).Unscoped().Model(&deviceModel{}).
		Where("sn = ? AND tenant_id = ? AND deleted_at IS NOT NULL", d.SN, d.TenantID).
		Updates(map[string]any{"deleted_at": nil, "department_id": d.DepartmentID, "name": d.Name,
			"location": d.Location, "online": false, "created_at": d.CreatedAt})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 1 {
		return nil
	}
	m := deviceModel{SN: d.SN, TenantID: d.TenantID, DepartmentID: d.DepartmentID, Name: d.Name,
		Location: d.Location, CreatedAt: d.CreatedAt}
	return mapErr(r.db.WithContext(ctx).Create(&m).Error, domain.ErrNotFound, domain.ErrConflict)
}

func (r *DeviceRepo) Get(ctx context.Context, sn string) (*domain.Device, error) {
	var m deviceModel
	if err := r.db.WithContext(ctx).First(&m, "sn = ?", sn).Error; err != nil {
		return nil, mapErr(err, domain.ErrNotFound, domain.ErrConflict)
	}
	return toDevice(m), nil
}

func (r *DeviceRepo) List(ctx context.Context, s domain.Scope, limit, offset int) ([]domain.Device, error) {
	q := r.db.WithContext(ctx).Where("tenant_id = ?", s.TenantID)
	if !s.All {
		if len(s.Departments) == 0 {
			return nil, nil
		}
		q = q.Where("department_id IN ?", s.Departments)
	}
	var ms []deviceModel
	if err := q.Order("sn").Limit(limit).Offset(offset).Find(&ms).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Device, len(ms))
	for i, m := range ms {
		out[i] = *toDevice(m)
	}
	return out, nil
}

func (r *DeviceRepo) Update(ctx context.Context, d *domain.Device) error {
	res := r.db.WithContext(ctx).Model(&deviceModel{}).Where("sn = ?", d.SN).
		Updates(map[string]any{"name": d.Name, "location": d.Location, "department_id": d.DepartmentID})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *DeviceRepo) Delete(ctx context.Context, sn string) error {
	res := r.db.WithContext(ctx).Delete(&deviceModel{}, "sn = ?", sn)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *DeviceRepo) update(ctx context.Context, sn string, vals map[string]any) error {
	return r.db.WithContext(ctx).Model(&deviceModel{}).Where("sn = ?", sn).Updates(vals).Error
}

func (r *DeviceRepo) TouchStatus(ctx context.Context, sn string, status json.RawMessage, fwVer string, at time.Time) error {
	vals := map[string]any{"last_status": []byte(status), "last_seen_at": at}
	if fwVer != "" {
		vals["fw_ver"] = fwVer
	}
	return r.update(ctx, sn, vals)
}

func (r *DeviceRepo) SetOnline(ctx context.Context, sn string, online bool, at time.Time) error {
	return r.update(ctx, sn, map[string]any{"online": online, "last_online_at": at})
}

func (r *DeviceRepo) SetSettings(ctx context.Context, sn string, settings json.RawMessage, serverRev int, at time.Time) error {
	return r.update(ctx, sn, map[string]any{"settings": []byte(settings), "server_rev": serverRev, "last_seen_at": at})
}

func (r *DeviceRepo) SetFwVer(ctx context.Context, sn, ver string) error {
	return r.update(ctx, sn, map[string]any{"fw_ver": ver})
}
