package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"foam/internal/domain"
	"foam/internal/testutil"
)

type env struct {
	svc   *Service
	trips *testutil.TripRepo
	pub   *testutil.Publisher
	bus   *testutil.Bus
	devs  *testutil.DeviceRepo
	fw    *testutil.FirmwareRepo
}

func setup() env {
	e := env{
		trips: testutil.NewTripRepo(), pub: &testutil.Publisher{}, bus: &testutil.Bus{},
		devs: testutil.NewDeviceRepo(domain.Device{SN: "S1", TenantID: "t1", DepartmentID: "d1"}),
		fw:   testutil.NewFirmwareRepo(),
	}
	e.svc = New(e.devs, e.trips, &testutil.StatusRepo{}, &testutil.ConfigRepo{}, e.fw, e.pub, e.bus,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	return e
}

func chunk(sn string, from, to int, last bool, event string) domain.Chunk {
	c := domain.Chunk{SN: sn, TripID: "trip-1", From: from, To: to, Last: last}
	for i := from; i <= to; i++ {
		c.Rows = append(c.Rows, domain.Record{Seq: i, Event: event})
	}
	return c
}

func TestRecAcksAfterCommit(t *testing.T) {
	e := setup()
	if err := e.svc.Rec(context.Background(), chunk("S1", 0, 19, false, "SAMPLE")); err != nil {
		t.Fatal(err)
	}
	if len(e.pub.Sent) != 1 || e.pub.Sent[0].Kind != "ack" || e.pub.Sent[0].Upto != 19 || e.pub.Sent[0].Body != "trip-1" {
		t.Fatalf("ack: %+v", e.pub.Sent)
	}
}

func TestRecNoAckWhenStoreFails(t *testing.T) {
	e := setup()
	e.trips.Fail = errors.New("db down")
	if err := e.svc.Rec(context.Background(), chunk("S1", 0, 19, false, "SAMPLE")); err == nil {
		t.Fatal("expected error")
	}
	if len(e.pub.Sent) != 0 {
		t.Fatalf("must not ack when the write failed: %+v", e.pub.Sent)
	}
}

func TestRecNeverAcksPastGap(t *testing.T) {
	e := setup()
	ctx := context.Background()
	_ = e.svc.Rec(ctx, chunk("S1", 0, 19, false, "SAMPLE"))
	_ = e.svc.Rec(ctx, chunk("S1", 40, 59, false, "SAMPLE")) // chunk 2 missing
	last := e.pub.Sent[len(e.pub.Sent)-1]
	if last.Upto != 19 {
		t.Fatalf("ack must stay at 19 across the gap, got %d", last.Upto)
	}
	_ = e.svc.Rec(ctx, chunk("S1", 20, 39, false, "SAMPLE")) // gap filled
	if got := e.pub.Sent[len(e.pub.Sent)-1].Upto; got != 59 {
		t.Fatalf("after filling the gap want 59, got %d", got)
	}
}

func TestRecDuplicateIsReAckedAndStoredOnce(t *testing.T) {
	e := setup()
	ctx := context.Background()
	c := chunk("S1", 0, 5, true, "SAMPLE")
	_ = e.svc.Rec(ctx, c)
	_ = e.svc.Rec(ctx, c)
	if len(e.pub.Sent) != 2 || e.pub.Sent[1].Upto != 5 {
		t.Fatalf("expected re-ack, got %+v", e.pub.Sent)
	}
	if n := len(e.trips.Rows["trip-1"]); n != 6 {
		t.Fatalf("rows stored %d, want 6", n)
	}
	if tr, _ := e.trips.GetTrip(ctx, "trip-1"); !tr.Complete {
		t.Error("trip should be complete after the last chunk")
	}
}

func TestRecFirstChunkMissingRowZeroIsNotAcked(t *testing.T) {
	e := setup()
	_ = e.svc.Rec(context.Background(), chunk("S1", 20, 39, false, "SAMPLE"))
	if len(e.pub.Sent) != 0 {
		t.Fatalf("no contiguous rows from 0, must not ack: %+v", e.pub.Sent)
	}
}

func TestUnregisteredDeviceIsRejectedWithoutAck(t *testing.T) {
	e := setup()
	err := e.svc.Rec(context.Background(), chunk("UNKNOWN", 0, 3, true, "SAMPLE"))
	if !errors.Is(err, domain.ErrUnregistered) {
		t.Fatalf("want ErrUnregistered, got %v", err)
	}
	if len(e.pub.Sent) != 0 || len(e.trips.Trips) != 0 {
		t.Fatal("nothing may be stored or acked for an unregistered device")
	}
	if err := e.svc.Online(context.Background(), "UNKNOWN", true); !errors.Is(err, domain.ErrUnregistered) {
		t.Fatalf("online: %v", err)
	}
}

func TestAlarmRowsEmitEvents(t *testing.T) {
	e := setup()
	c := chunk("S1", 0, 1, true, "SAMPLE")
	c.Rows[1].Event = domain.EventAlarmHigh
	_ = e.svc.Rec(context.Background(), c)
	if len(e.bus.Events) != 1 || e.bus.Events[0].Kind != "alarm" || e.bus.Events[0].TenantID != "t1" {
		t.Fatalf("events: %+v", e.bus.Events)
	}
}

func TestOTAOkClearsRetainedFirmware(t *testing.T) {
	e := setup()
	ctx := context.Background()
	_ = e.fw.SaveJob(ctx, &domain.OTAJob{SN: "S1", Filename: "mCOLD_0.7.1.bin", State: domain.OTAPending})
	if err := e.svc.OTAState(ctx, "S1", domain.OTAState{Ver: "0.7.1", State: domain.OTAOK}); err != nil {
		t.Fatal(err)
	}
	if len(e.pub.Sent) != 1 || e.pub.Sent[0].Kind != "firmware" || e.pub.Sent[0].Body != "" {
		t.Fatalf("retained firmware must be cleared with an empty payload: %+v", e.pub.Sent)
	}
	if j, _ := e.fw.GetJob(ctx, "S1"); j.State != domain.OTAOK {
		t.Errorf("job state %q", j.State)
	}
	if d, _ := e.devs.Get(ctx, "S1"); d.FwVer != "0.7.1" {
		t.Errorf("fw_ver %q", d.FwVer)
	}
}

func TestStatusUpdatesDeviceAndEmits(t *testing.T) {
	e := setup()
	ctx := context.Background()
	if err := e.svc.Status(ctx, "S1", domain.Status{Raw: []byte(`{"fw":{"ver":"0.7.0"}}`), FwVer: "0.7.0"}); err != nil {
		t.Fatal(err)
	}
	d, _ := e.devs.Get(ctx, "S1")
	if d.LastSeenAt == nil || d.FwVer != "0.7.0" || len(e.bus.Events) != 1 {
		t.Fatalf("device %+v events %d", d, len(e.bus.Events))
	}
}
