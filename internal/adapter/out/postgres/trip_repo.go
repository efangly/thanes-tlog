package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"foam/internal/domain"
	"foam/internal/port"
)

type TripRepo struct{ db *gorm.DB }

func NewTripRepo(db *gorm.DB) *TripRepo { return &TripRepo{db: db} }

var _ port.TripRepo = (*TripRepo)(nil)

func toTrip(m tripModel) domain.Trip {
	return domain.Trip{TripID: m.TripID, SN: m.SN, TripDate: m.TripDate, TripNumber: m.TripNumber,
		PartsTotal: m.PartsTotal, LastSeq: m.LastSeq, AckedUpto: m.AckedUpto, Complete: m.Complete,
		StartedAt: m.StartedAt, EndedAt: m.EndedAt, MinTemp: m.MinTemp, MaxTemp: m.MaxTemp,
		Alarms: m.Alarms, CreatedAt: m.CreatedAt}
}

func toRecord(m recordModel) domain.Record {
	return domain.Record{TripID: m.TripID, SN: m.SN, Seq: m.Seq, TS: m.TS, TimeOK: m.TimeOK, Event: m.Event,
		Temp: m.Temp, TempMin: m.TempMin, TempMax: m.TempMax, Alarm: m.Alarm, GnssState: m.GnssState,
		Latitude: m.Latitude, Longitude: m.Longitude, Motion: m.Motion, Battery: m.Battery,
		Internet: m.Internet, Boot: m.Boot, UpS: m.UpS}
}

// SaveChunk runs in one transaction; the trip row is locked so concurrent
// chunks of the same trip serialise and the contiguous ack point is exact.
func (r *TripRepo) SaveChunk(ctx context.Context, c domain.Chunk) (domain.ChunkResult, error) {
	var res domain.ChunkResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lastSeq := -1
		if c.Last {
			lastSeq = c.To
		}
		seed := tripModel{TripID: c.TripID, SN: c.SN, TripDate: c.TripDate, TripNumber: c.TripNumber,
			PartsTotal: c.Parts, LastSeq: lastSeq, AckedUpto: -1, CreatedAt: time.Now().UTC()}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "trip_id"}},
			DoUpdates: clause.Assignments(map[string]any{
				"parts_total": gorm.Expr("GREATEST(trips.parts_total, EXCLUDED.parts_total)"),
				"last_seq":    gorm.Expr("GREATEST(trips.last_seq, EXCLUDED.last_seq)"),
			}),
		}).Create(&seed).Error; err != nil {
			return err
		}

		var trip tripModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", c.TripID).Error; err != nil {
			return err
		}

		rows := make([]recordModel, 0, len(c.Rows))
		for _, x := range c.Rows {
			ts := x.TS
			if !x.TimeOK || ts.IsZero() {
				ts = trip.CreatedAt // stable fallback keeps (trip_id, seq, ts) idempotent
			}
			rows = append(rows, recordModel{TripID: c.TripID, Seq: x.Seq, TS: ts.UTC(), SN: c.SN,
				TimeOK: x.TimeOK, Event: x.Event, Temp: x.Temp, TempMin: x.TempMin, TempMax: x.TempMax,
				Alarm: x.Alarm, GnssState: x.GnssState, Latitude: x.Latitude, Longitude: x.Longitude,
				Motion: x.Motion, Battery: x.Battery, Internet: x.Internet, Boot: x.Boot, UpS: x.UpS})
		}
		if len(rows) > 0 {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error; err != nil {
				return err
			}
		}

		var seqs []int
		if err := tx.Model(&recordModel{}).Where("trip_id = ? AND seq > ?", c.TripID, trip.AckedUpto).
			Order("seq").Pluck("seq", &seqs).Error; err != nil {
			return err
		}
		upto := domain.ContiguousUpto(trip.AckedUpto, seqs)
		complete := trip.LastSeq >= 0 && upto >= trip.LastSeq

		if upto != trip.AckedUpto || complete != trip.Complete {
			if err := tx.Model(&tripModel{}).Where("trip_id = ?", c.TripID).
				Updates(map[string]any{"acked_upto": upto, "complete": complete}).Error; err != nil {
				return err
			}
		}
		if complete && !trip.Complete {
			if err := tx.Exec(`UPDATE trips t SET
				started_at = a.s, ended_at = a.e, min_temp = a.mn, max_temp = a.mx, alarms = a.al
				FROM (SELECT MIN(ts) FILTER (WHERE time_ok) s, MAX(ts) FILTER (WHERE time_ok) e,
				             MIN(temp) mn, MAX(temp) mx,
				             COUNT(*) FILTER (WHERE event IN ('ALARM_HIGH','ALARM_LOW','ALARM_PROBE')) al
				      FROM trip_records WHERE trip_id = ?) a
				WHERE t.trip_id = ?`, c.TripID, c.TripID).Error; err != nil {
				return err
			}
		}
		res = domain.ChunkResult{Upto: upto, Complete: complete}
		return nil
	})
	return res, err
}

func (r *TripRepo) GetTrip(ctx context.Context, tripID string) (*domain.Trip, error) {
	// trip_id is a uuid column: Postgres rejects other text with an error, not "no rows".
	if _, err := uuid.Parse(tripID); err != nil {
		return nil, domain.ErrNotFound
	}
	var m tripModel
	if err := r.db.WithContext(ctx).First(&m, "trip_id = ?", tripID).Error; err != nil {
		return nil, mapErr(err, domain.ErrNotFound, domain.ErrConflict)
	}
	t := toTrip(m)
	return &t, nil
}

func (r *TripRepo) ListTrips(ctx context.Context, sn string, limit, offset int) ([]domain.Trip, error) {
	var ms []tripModel
	if err := r.db.WithContext(ctx).Where("sn = ?", sn).Order("created_at DESC").
		Limit(limit).Offset(offset).Find(&ms).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Trip, len(ms))
	for i, m := range ms {
		out[i] = toTrip(m)
	}
	return out, nil
}

func (r *TripRepo) QueryRecords(ctx context.Context, q domain.RecordQuery) ([]domain.Record, error) {
	tx := r.db.WithContext(ctx).Model(&recordModel{})
	if q.TripID != "" {
		tx = tx.Where("trip_id = ?", q.TripID)
	} else {
		tx = tx.Where("sn = ?", q.SN)
	}
	if q.From != nil {
		tx = tx.Where("ts >= ?", *q.From)
	}
	if q.To != nil {
		tx = tx.Where("ts <= ?", *q.To)
	}
	if len(q.Events) > 0 {
		tx = tx.Where("event IN ?", q.Events)
	}
	var ms []recordModel
	if err := tx.Order("ts, seq").Limit(q.Limit).Offset(q.Offset).Find(&ms).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Record, len(ms))
	for i, m := range ms {
		out[i] = toRecord(m)
	}
	return out, nil
}
