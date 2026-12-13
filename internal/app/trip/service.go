// Package trip serves trip, temperature record and alarm-event queries.
package trip

import (
	"context"

	"foam/internal/app/device"
	"foam/internal/domain"
	"foam/internal/port"
)

type Service struct {
	devices port.DeviceRepo
	trips   port.TripRepo
}

func New(d port.DeviceRepo, t port.TripRepo) *Service { return &Service{devices: d, trips: t} }

var _ port.TripService = (*Service)(nil)

func (s *Service) Trips(ctx context.Context, p domain.Principal, sn string, limit, offset int) ([]domain.Trip, error) {
	if _, err := device.Load(ctx, s.devices, p, sn); err != nil {
		return nil, err
	}
	return s.trips.ListTrips(ctx, sn, limit, offset)
}

func (s *Service) Trip(ctx context.Context, p domain.Principal, tripID string) (*domain.Trip, error) {
	t, err := s.trips.GetTrip(ctx, tripID)
	if err != nil {
		return nil, err
	}
	if _, err := device.Load(ctx, s.devices, p, t.SN); err != nil {
		return nil, err
	}
	return t, nil
}

// Records returns rows for a trip (q.TripID) or a device (q.SN), scope-checked.
func (s *Service) Records(ctx context.Context, p domain.Principal, q domain.RecordQuery) ([]domain.Record, error) {
	if q.TripID != "" {
		t, err := s.Trip(ctx, p, q.TripID)
		if err != nil {
			return nil, err
		}
		q.SN = t.SN
	} else if _, err := device.Load(ctx, s.devices, p, q.SN); err != nil {
		return nil, err
	}
	return s.trips.QueryRecords(ctx, q)
}

// Events is Records restricted to alarm/event rows (all non-SAMPLE by default).
func (s *Service) Events(ctx context.Context, p domain.Principal, q domain.RecordQuery) ([]domain.Record, error) {
	if len(q.Events) == 0 {
		q.Events = domain.AlarmEvents
	}
	return s.Records(ctx, p, q)
}
