package firmware_test

import (
	"context"
	"errors"
	"testing"

	"foam/internal/app/firmware"
	"foam/internal/domain"
	"foam/internal/testutil"
)

var super = domain.Principal{TenantID: "t1", Role: domain.RoleAdmin, RawRole: "SUPER"}

// A file that could not be registered must not stay and block the next attempt.
func TestUploadRemovesFileWhenRegisterFails(t *testing.T) {
	repo, files := testutil.NewFirmwareRepo(), testutil.NewFileStore()
	// Registered by hand, the file itself lives elsewhere.
	_ = repo.CreateFirmware(context.Background(), &domain.Firmware{Filename: "a.bin", Version: "1"})
	s := firmware.New(testutil.NewDeviceRepo(), repo, &testutil.Publisher{}, files)

	_, err := s.Upload(context.Background(), super, domain.Firmware{Filename: "a.bin", Version: "2"}, []byte("x"))
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	if len(files.Files) != 0 {
		t.Errorf("orphan file left: %v", files.Files)
	}
}

func TestDeleteClearsRetainedAfterFailedJob(t *testing.T) {
	ctx := context.Background()
	repo, files, pub := testutil.NewFirmwareRepo(), testutil.NewFileStore(), &testutil.Publisher{}
	s := firmware.New(testutil.NewDeviceRepo(), repo, pub, files)
	f, err := s.Upload(ctx, super, domain.Firmware{Filename: "a.bin", Version: "1"}, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	_ = repo.SaveJob(ctx, &domain.OTAJob{SN: "A1", FirmwareID: f.ID, State: domain.OTAFailed})

	if err := s.Delete(ctx, super, f.ID); err != nil {
		t.Fatal(err)
	}
	if len(pub.Sent) != 1 || pub.Sent[0].SN != "A1" || pub.Sent[0].Body != "" {
		t.Errorf("published %v, want a clear for A1", pub.Sent)
	}
	if len(files.Files) != 0 {
		t.Errorf("file left: %v", files.Files)
	}
}

func TestUploadWithoutStorage(t *testing.T) {
	s := firmware.New(testutil.NewDeviceRepo(), testutil.NewFirmwareRepo(), &testutil.Publisher{}, nil)
	_, err := s.Upload(context.Background(), super, domain.Firmware{Filename: "a.bin", Version: "1"}, []byte("x"))
	if !errors.Is(err, domain.ErrNoStorage) {
		t.Fatalf("err = %v", err)
	}
}
