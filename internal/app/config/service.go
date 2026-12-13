// Package config pushes configuration documents to devices over MQTT.
package config

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"foam/internal/app/device"
	"foam/internal/domain"
	"foam/internal/port"
)

type Service struct {
	devices port.DeviceRepo
	repo    port.ConfigRepo
	pub     port.Publisher
	box     port.SecretBox
	now     func() time.Time
}

func New(d port.DeviceRepo, r port.ConfigRepo, pub port.Publisher, box port.SecretBox) *Service {
	return &Service{devices: d, repo: r, pub: pub, box: box, now: time.Now}
}

var _ port.ConfigService = (*Service)(nil)

// Push validates the request against the device's reported `editable` /
// `trip_locked` lists, stores it as the next rev (Wi-Fi passwords encrypted)
// and publishes the retained document.
func (s *Service) Push(ctx context.Context, p domain.Principal, sn string, req domain.ConfigRequest) (*domain.DeviceConfig, error) {
	if !p.IsAdmin() {
		return nil, domain.ErrForbidden
	}
	d, err := device.Load(ctx, s.devices, p, sn)
	if err != nil {
		return nil, err
	}
	if len(req.Config) == 0 && req.Wifi == nil && req.OTABase == nil {
		return nil, fmt.Errorf("%w: nothing to change", domain.ErrInvalid)
	}
	if err := validate(d, req); err != nil {
		return nil, err
	}

	cfgJSON, _ := json.Marshal(req.Config)
	row := &domain.DeviceConfig{SN: sn, Config: cfgJSON, State: domain.ConfigPending,
		CreatedBy: p.Subject, CreatedAt: s.now().UTC()}
	if req.OTABase != nil {
		row.OTABase = *req.OTABase
	}
	if req.Wifi != nil {
		stored := domain.WifiChange{Del: req.Wifi.Del}
		for _, w := range req.Wifi.Add {
			enc, err := s.box.Encrypt(w.Pass)
			if err != nil {
				return nil, err
			}
			w.Pass = enc
			stored.Add = append(stored.Add, w)
		}
		row.Wifi, _ = json.Marshal(stored)
	}
	if err := s.repo.Create(ctx, row); err != nil { // assigns row.Rev
		return nil, err
	}

	doc := map[string]any{"rev": row.Rev}
	if len(req.Config) > 0 {
		doc["config"] = req.Config
	}
	if req.Wifi != nil {
		doc["wifi"] = req.Wifi // plaintext only on the wire
	}
	if req.OTABase != nil {
		doc["ota_base"] = *req.OTABase
	}
	raw, _ := json.Marshal(doc)
	if err := s.pub.PublishConfig(ctx, sn, raw); err != nil {
		return row, fmt.Errorf("%w: %v", domain.ErrPublish, err)
	}
	return row, nil
}

func (s *Service) History(ctx context.Context, p domain.Principal, sn string, limit int) ([]domain.DeviceConfig, error) {
	if _, err := device.Load(ctx, s.devices, p, sn); err != nil {
		return nil, err
	}
	return s.repo.List(ctx, sn, limit)
}

func validate(d *domain.Device, req domain.ConfigRequest) error {
	if len(req.Config) > 0 {
		editable, locked, err := domain.EditableFields(d.Settings)
		if err != nil {
			return err
		}
		active := tripActive(d.LastStatus)
		keys := make([]string, 0, len(req.Config))
		for k := range req.Config {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !editable[k] {
				return fmt.Errorf("%w: %q is not editable", domain.ErrInvalid, k)
			}
			if active && locked[k] {
				return fmt.Errorf("%w: %q is locked while a trip is running", domain.ErrConflict, k)
			}
		}
	}
	if req.Wifi != nil {
		if len(req.Wifi.Add) == 0 && len(req.Wifi.Del) == 0 {
			return fmt.Errorf("%w: wifi needs add or del", domain.ErrInvalid)
		}
		for _, w := range req.Wifi.Add {
			if err := w.Validate(); err != nil {
				return err
			}
		}
		for _, x := range req.Wifi.Del {
			switch v := x.(type) {
			case string:
			case float64:
				if v < 1 || v > 5 {
					return fmt.Errorf("%w: wifi del slot must be 1..5", domain.ErrInvalid)
				}
			default:
				return fmt.Errorf("%w: wifi del must be slot number or ssid", domain.ErrInvalid)
			}
		}
	}
	return nil
}

func tripActive(status json.RawMessage) bool {
	var s struct {
		Trip struct {
			Active bool `json:"active"`
		} `json:"trip"`
	}
	_ = json.Unmarshal(status, &s)
	return s.Trip.Active
}
