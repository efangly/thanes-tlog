package postgres

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"foam/internal/domain"
)

// Integration test against a real database. Run with:
//
//	TEST_DATABASE_URL=postgres://user:pass@localhost:5432/foam_test?sslmode=disable go test ./internal/adapter/out/postgres
//
// TEST_TIMESCALE=1 also exercises the hypertable/compression migration.
func testDB(t *testing.T) (ctx context.Context, devs *DeviceRepo, trips *TripRepo, cfgs *ConfigRepo) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	opt := MigrateOptions{Timescale: os.Getenv("TEST_TIMESCALE") == "1"}
	if err := Migrate(db, opt, log); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db, opt, log); err != nil { // idempotent
		t.Fatalf("second migrate: %v", err)
	}
	return context.Background(), NewDeviceRepo(db), NewTripRepo(db), NewConfigRepo(db)
}

func f(v float64) *float64 { return &v }

func rows(from, to int, timeOK bool) []domain.Record {
	var out []domain.Record
	for i := from; i <= to; i++ {
		r := domain.Record{Seq: i, Event: domain.EventSample, Temp: f(4 + float64(i)/10), TimeOK: timeOK}
		if timeOK {
			r.TS = time.Unix(1_790_000_000+int64(i)*300, 0).UTC()
		}
		if i == 2 {
			r.Event = domain.EventAlarmHigh
		}
		out = append(out, r)
	}
	return out
}

func TestSaveChunkIdempotentContiguousAndComplete(t *testing.T) {
	ctx, devs, trips, _ := testDB(t)
	sn := "IT-" + uuid.NewString()[:8]
	if err := devs.Create(ctx, &domain.Device{SN: sn, TenantID: "t1", DepartmentID: "d1", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	trip := uuid.NewString()
	chunk := func(from, to int, last bool, timeOK bool) domain.Chunk {
		return domain.Chunk{SN: sn, TripID: trip, TripDate: "20261007", TripNumber: 1, Parts: 2,
			From: from, To: to, Last: last, Rows: rows(from, to, timeOK)}
	}

	// chunk 2 arrives first: no contiguous prefix from seq 0
	res, err := trips.SaveChunk(ctx, chunk(5, 9, true, true))
	if err != nil || res.Upto != -1 || res.Complete {
		t.Fatalf("out of order chunk: %+v %v", res, err)
	}
	res, err = trips.SaveChunk(ctx, chunk(0, 4, false, true))
	if err != nil || res.Upto != 9 || !res.Complete {
		t.Fatalf("gap filled: %+v %v", res, err)
	}
	// resend: idempotent, same ack
	res, err = trips.SaveChunk(ctx, chunk(0, 4, false, true))
	if err != nil || res.Upto != 9 {
		t.Fatalf("resend: %+v %v", res, err)
	}
	got, _ := trips.QueryRecords(ctx, domain.RecordQuery{TripID: trip, Limit: 100})
	if len(got) != 10 {
		t.Fatalf("stored %d rows, want 10 (no duplicates)", len(got))
	}
	tr, err := trips.GetTrip(ctx, trip)
	if err != nil || !tr.Complete || tr.Alarms != 1 || tr.MinTemp == nil || *tr.MinTemp != 4 || tr.StartedAt == nil {
		t.Fatalf("trip aggregates: %+v %v", tr, err)
	}
	ev, _ := trips.QueryRecords(ctx, domain.RecordQuery{SN: sn, Events: []string{domain.EventAlarmHigh}, Limit: 10})
	if len(ev) != 1 || ev[0].Seq != 2 {
		t.Fatalf("event view: %+v", ev)
	}
}

func TestLatestAndRetireFirmware(t *testing.T) {
	ctx, _, _, cfgs := testDB(t)
	repo := NewFirmwareRepo(cfgs.db)
	sn := "IT-" + uuid.NewString()[:8]
	t.Cleanup(func() { cfgs.db.Where("sn = ?", sn).Delete(&firmwareModel{}) })
	for _, v := range []string{"1", "2"} {
		f := &domain.Firmware{SN: sn, Filename: sn + "-" + v + ".bin", Version: v, UploadedAt: time.Now()}
		if err := repo.CreateFirmware(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	if f, err := repo.LatestFirmware(ctx, sn); err != nil || f.Version != "2" {
		t.Fatalf("latest: %+v %v", f, err)
	}
	if err := repo.RetireFirmwares(ctx, sn); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.LatestFirmware(ctx, sn); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("after retire: %v", err)
	}
}

// The app uploads a whole trip that MQTT had partly delivered.
func TestWholeTripOverPartialChunks(t *testing.T) {
	ctx, devs, trips, _ := testDB(t)
	sn := "IT-" + uuid.NewString()[:8]
	_ = devs.Create(ctx, &domain.Device{SN: sn, TenantID: "t1", DepartmentID: "d1", CreatedAt: time.Now()})
	trip := uuid.NewString()
	for _, timeOK := range []bool{true} {
		part := domain.Chunk{SN: sn, TripID: trip, Parts: 2, From: 0, To: 4, Rows: rows(0, 4, timeOK)}
		whole := domain.Chunk{SN: sn, TripID: trip, From: 0, To: 9, Last: true, Rows: rows(0, 9, timeOK)}
		for _, c := range []domain.Chunk{part, whole, part} {
			if _, err := trips.SaveChunk(ctx, c); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, _ := trips.QueryRecords(ctx, domain.RecordQuery{TripID: trip, Limit: 100})
	tr, err := trips.GetTrip(ctx, trip)
	if err != nil || len(got) != 10 || !tr.Complete || tr.LastSeq != 9 {
		t.Fatalf("rows %d trip %+v %v", len(got), tr, err)
	}
}

func TestSaveChunkWithUnknownClockIsIdempotent(t *testing.T) {
	ctx, devs, trips, _ := testDB(t)
	sn := "IT-" + uuid.NewString()[:8]
	_ = devs.Create(ctx, &domain.Device{SN: sn, TenantID: "t1", DepartmentID: "d1", CreatedAt: time.Now()})
	trip := uuid.NewString()
	c := domain.Chunk{SN: sn, TripID: trip, Parts: 1, From: 0, To: 0, Last: true, Rows: rows(0, 0, false)}
	for i := 0; i < 3; i++ { // device resends because the ACK was lost
		if _, err := trips.SaveChunk(ctx, c); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, _ := trips.QueryRecords(ctx, domain.RecordQuery{TripID: trip, Limit: 10})
	if len(got) != 1 {
		t.Fatalf("rows without a device clock must not duplicate on resend, got %d", len(got))
	}
}

func TestConfigRevMonotonic(t *testing.T) {
	ctx, devs, _, cfgs := testDB(t)
	sn := "IT-" + uuid.NewString()[:8]
	_ = devs.Create(ctx, &domain.Device{SN: sn, TenantID: "t1", DepartmentID: "d1", CreatedAt: time.Now()})
	_ = devs.SetSettings(ctx, sn, []byte(`{}`), 5, time.Now()) // device already applied rev 5
	var last int
	for i := 0; i < 3; i++ {
		c := &domain.DeviceConfig{SN: sn, Config: []byte(`{"upload_period_s":600}`), State: domain.ConfigPending, CreatedAt: time.Now()}
		if err := cfgs.Create(ctx, c, func(domain.DeviceConfig) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if c.Rev <= last || c.Rev <= 5 {
			t.Fatalf("rev %d not above previous %d and device rev 5", c.Rev, last)
		}
		last = c.Rev
	}
	if err := cfgs.ApplyState(ctx, sn, domain.ConfigState{Rev: last, State: "ok"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	rows, _ := cfgs.List(ctx, sn, 10)
	if rows[0].Rev != last || rows[0].State != domain.ConfigOK || rows[0].AppliedAt == nil {
		t.Fatalf("applied state: %+v", rows[0])
	}
	if rows[1].State != domain.ConfigSuperseded || rows[2].State != domain.ConfigSuperseded {
		t.Fatalf("unanswered revs must be superseded: %+v", rows)
	}
}

func TestDeletedDeviceCanOnlyReturnToItsTenant(t *testing.T) {
	ctx, devs, _, cfgs := testDB(t)
	sn := "IT-" + uuid.NewString()[:8]
	dev := func(tenant, dept string) *domain.Device {
		return &domain.Device{SN: sn, TenantID: tenant, DepartmentID: dept, CreatedAt: time.Now()}
	}
	if err := devs.Create(ctx, dev("t1", "d1")); err != nil {
		t.Fatal(err)
	}
	if err := devs.Delete(ctx, sn); err != nil {
		t.Fatal(err)
	}
	if _, err := devs.Get(ctx, sn); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("get deleted: %v", err)
	}
	if err := devs.Delete(ctx, sn); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	c := &domain.DeviceConfig{SN: sn, Config: []byte(`{}`), State: domain.ConfigPending, CreatedAt: time.Now()}
	if err := cfgs.Create(ctx, c, func(domain.DeviceConfig) error { return nil }); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("config for deleted device: %v", err)
	}
	if err := devs.Create(ctx, dev("t2", "d9")); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("other tenant: %v", err)
	}
	if err := devs.Create(ctx, dev("t1", "d2")); err != nil {
		t.Fatalf("same tenant: %v", err)
	}
	if got, err := devs.Get(ctx, sn); err != nil || got.DepartmentID != "d2" {
		t.Fatalf("restored: %+v %v", got, err)
	}
	if err := devs.Create(ctx, dev("t1", "d2")); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate of a live device: %v", err)
	}
}

func TestJobsByFirmwareAndDelete(t *testing.T) {
	ctx, _, _, cfgs := testDB(t)
	repo := NewFirmwareRepo(cfgs.db)
	sn := "IT-" + uuid.NewString()[:8]
	f := &domain.Firmware{SN: sn, Filename: sn + ".bin", Version: "1", UploadedAt: time.Now()}
	if err := repo.CreateFirmware(ctx, f); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cfgs.db.Where("sn = ?", sn).Delete(&firmwareModel{})
		cfgs.db.Where("sn = ?", sn).Delete(&otaJobModel{})
	})
	if err := repo.SaveJob(ctx, &domain.OTAJob{SN: sn, FirmwareID: f.ID, State: domain.OTAPending}); err != nil {
		t.Fatal(err)
	}
	if jobs, err := repo.JobsByFirmware(ctx, f.ID); err != nil || len(jobs) != 1 || jobs[0].SN != sn {
		t.Fatalf("jobs: %+v %v", jobs, err)
	}
	if err := repo.DeleteFirmware(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetFirmware(ctx, f.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}
