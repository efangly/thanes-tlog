// Package ingest handles messages coming from devices over MQTT.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"foam/internal/domain"
	"foam/internal/port"
)

type Service struct {
	devices  port.DeviceRepo
	trips    port.TripRepo
	statuses port.StatusRepo
	configs  port.ConfigRepo
	firmware port.FirmwareRepo
	pub      port.Publisher
	bus      port.EventBus
	log      *slog.Logger
	now      func() time.Time
}

func New(d port.DeviceRepo, t port.TripRepo, st port.StatusRepo, c port.ConfigRepo,
	f port.FirmwareRepo, pub port.Publisher, bus port.EventBus, log *slog.Logger) *Service {
	return &Service{devices: d, trips: t, statuses: st, configs: c, firmware: f, pub: pub, bus: bus, log: log, now: time.Now}
}

var _ port.Ingest = (*Service)(nil)

// device returns the registered device or ErrUnregistered.
func (s *Service) device(ctx context.Context, sn string) (*domain.Device, error) {
	d, err := s.devices.Get(ctx, sn)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, domain.ErrUnregistered
	}
	return d, err
}

func (s *Service) emit(d *domain.Device, kind string, payload any) {
	raw, _ := json.Marshal(payload)
	s.bus.Publish(port.Event{Kind: kind, SN: d.SN, TenantID: d.TenantID,
		DepartmentID: d.DepartmentID, Time: s.now(), Payload: raw})
}

// Rec stores a chunk and ACKs only after the rows are committed. Duplicate
// chunks are re-ACKed. The ACK never passes a gap.
func (s *Service) Rec(ctx context.Context, c domain.Chunk) error {
	d, err := s.device(ctx, c.SN)
	if err != nil {
		return err
	}
	for i := range c.Rows {
		c.Rows[i].SN = c.SN
		c.Rows[i].TripID = c.TripID
	}
	res, err := s.trips.SaveChunk(ctx, c)
	if err != nil {
		return err // no ACK: device retries with backoff
	}
	for _, r := range c.Rows {
		if r.Event != domain.EventSample && r.Event != "" && isAlarmEvent(r.Event) {
			s.emit(d, "alarm", map[string]any{"trip_id": c.TripID, "seq": r.Seq, "event": r.Event, "alarm": r.Alarm, "temp": r.Temp})
		}
	}
	if res.Upto < 0 {
		s.log.Warn("rec chunk not contiguous from 0, not acking", "sn", c.SN, "trip", c.TripID, "from", c.From)
		return nil
	}
	if err := s.pub.PublishAck(ctx, c.SN, c.TripID, res.Upto); err != nil {
		return err
	}
	return nil
}

func isAlarmEvent(e string) bool {
	for _, a := range domain.AlarmEvents {
		if a == e {
			return true
		}
	}
	return false
}

func (s *Service) Status(ctx context.Context, sn string, st domain.Status) error {
	d, err := s.device(ctx, sn)
	if err != nil {
		return err
	}
	at := s.now().UTC()
	if err := s.devices.TouchStatus(ctx, sn, st.Raw, st.FwVer, at); err != nil {
		return err
	}
	if err := s.statuses.Append(ctx, sn, at, st.Raw); err != nil {
		s.log.Warn("status log append failed", "sn", sn, "err", err)
	}
	s.emit(d, "status", st.Raw)
	return nil
}

func (s *Service) Online(ctx context.Context, sn string, online bool) error {
	d, err := s.device(ctx, sn)
	if err != nil {
		return err
	}
	if err := s.devices.SetOnline(ctx, sn, online, s.now().UTC()); err != nil {
		return err
	}
	s.emit(d, "online", map[string]bool{"online": online})
	return nil
}

func (s *Service) Settings(ctx context.Context, sn string, raw json.RawMessage, serverRev int) error {
	if _, err := s.device(ctx, sn); err != nil {
		return err
	}
	return s.devices.SetSettings(ctx, sn, raw, serverRev, s.now().UTC())
}

func (s *Service) ConfigState(ctx context.Context, sn string, st domain.ConfigState) error {
	d, err := s.device(ctx, sn)
	if err != nil {
		return err
	}
	if err := s.configs.ApplyState(ctx, sn, st, s.now().UTC()); err != nil {
		return err
	}
	s.emit(d, "config", map[string]any{"rev": st.Rev, "state": st.State})
	return nil
}

func (s *Service) OTAState(ctx context.Context, sn string, st domain.OTAState) error {
	d, err := s.device(ctx, sn)
	if err != nil {
		return err
	}
	job, err := s.firmware.GetJob(ctx, sn)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if job != nil {
		job.State, job.Pct, job.Reason, job.UpdatedAt = st.State, st.Pct, st.Reason, s.now().UTC()
		if err := s.firmware.SaveJob(ctx, job); err != nil {
			return err
		}
	}
	if st.State == domain.OTAOK {
		if st.Ver != "" {
			if err := s.devices.SetFwVer(ctx, sn, st.Ver); err != nil {
				return err
			}
		}
		// Spec: clear the retained firmware message after `ok`.
		if err := s.pub.PublishFirmware(ctx, sn, ""); err != nil {
			s.log.Warn("clear retained firmware failed", "sn", sn, "err", err)
		}
	}
	s.emit(d, "ota", map[string]any{"state": st.State, "pct": st.Pct, "ver": st.Ver, "reason": st.Reason})
	return nil
}
