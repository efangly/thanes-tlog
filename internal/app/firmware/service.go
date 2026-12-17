// Package firmware manages firmware metadata and OTA jobs.
package firmware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"foam/internal/app/device"
	"foam/internal/domain"
	"foam/internal/port"
)

type Service struct {
	devices port.DeviceRepo
	repo    port.FirmwareRepo
	pub     port.Publisher
	files   port.FileStore // nil when file storage is not configured
	now     func() time.Time
}

func New(d port.DeviceRepo, r port.FirmwareRepo, pub port.Publisher, files port.FileStore) *Service {
	return &Service{devices: d, repo: r, pub: pub, files: files, now: time.Now}
}

var _ port.FirmwareService = (*Service)(nil)

func (s *Service) Create(ctx context.Context, p domain.Principal, f domain.Firmware) (*domain.Firmware, error) {
	if err := s.checkNew(ctx, p, f); err != nil {
		return nil, err
	}
	f.UploadedAt = s.now().UTC()
	if err := s.repo.CreateFirmware(ctx, &f); err != nil {
		return nil, err
	}
	return s.withURL(&f), nil
}

// checkNew is what registering and uploading share: who may, and a usable entry.
func (s *Service) checkNew(ctx context.Context, p domain.Principal, f domain.Firmware) error {
	if !p.IsSuper() {
		return domain.ErrForbidden
	}
	// The topic carries the filename only; reject anything path-like.
	if f.Filename == "" || path.Base(f.Filename) != f.Filename || strings.ContainsAny(f.Filename, " \\") {
		return fmt.Errorf("%w: filename must be a bare file name", domain.ErrInvalid)
	}
	if f.Version == "" {
		return fmt.Errorf("%w: version is required", domain.ErrInvalid)
	}
	if f.SN != "" {
		// A hotfix pins the device, so it takes the same scope as any write to it.
		if _, err := device.Load(ctx, s.devices, p, f.SN); err != nil {
			return err
		}
	}
	return nil
}

// uploadName is stricter than a registered name: it becomes part of a download URL.
var uploadName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}\.bin$`)

func (s *Service) Upload(ctx context.Context, p domain.Principal, f domain.Firmware, data []byte) (*domain.Firmware, error) {
	if err := s.checkNew(ctx, p, f); err != nil {
		return nil, err
	}
	if !uploadName.MatchString(f.Filename) {
		return nil, fmt.Errorf("%w: filename must end in .bin and use only letters, digits and . _ + -", domain.ErrInvalid)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: file is empty", domain.ErrInvalid)
	}
	if s.files == nil {
		return nil, domain.ErrNoStorage
	}
	sum := sha256.Sum256(data)
	f.SHA256 = hex.EncodeToString(sum[:])
	if err := s.files.Put(ctx, f.Filename, data); err != nil {
		return nil, err
	}
	// Registered only now: from here on a box may be told to fetch it.
	f.UploadedAt = s.now().UTC()
	if err := s.repo.CreateFirmware(ctx, &f); err != nil {
		// The request may be gone, the orphan file must not stay and block a retry.
		if derr := s.files.Delete(context.WithoutCancel(ctx), f.Filename); derr != nil {
			return nil, errors.Join(err, derr)
		}
		return nil, err
	}
	return s.withURL(&f), nil
}

// Delete refuses while a device still has to fetch the file.
func (s *Service) Delete(ctx context.Context, p domain.Principal, id uint) error {
	if !p.IsSuper() {
		return domain.ErrForbidden
	}
	if s.files == nil {
		return domain.ErrNoStorage
	}
	f, err := s.repo.GetFirmware(ctx, id)
	if err != nil {
		return err
	}
	jobs, err := s.repo.JobsByFirmware(ctx, id)
	if err != nil {
		return err
	}
	var waiting []string
	for _, j := range jobs {
		if !domain.OTADone(j.State) {
			waiting = append(waiting, j.SN)
		}
	}
	if len(waiting) > 0 {
		return fmt.Errorf("%w: OTA still running on %s", domain.ErrConflict, strings.Join(waiting, ", "))
	}
	// A job that ended badly leaves the filename retained on the broker.
	for _, j := range jobs {
		if j.State != domain.OTAOK {
			if err := s.pub.PublishFirmware(ctx, j.SN, ""); err != nil {
				return fmt.Errorf("%w: %v", domain.ErrPublish, err)
			}
		}
	}
	// File first: if the row then stays, deleting again finishes the job.
	if err := s.files.Delete(ctx, f.Filename); err != nil {
		return err
	}
	return s.repo.DeleteFirmware(ctx, id)
}

func (s *Service) withURL(f *domain.Firmware) *domain.Firmware {
	if s.files != nil {
		f.URL = s.files.URL(f.Filename)
	}
	return f
}

func (s *Service) List(ctx context.Context, p domain.Principal, limit, offset int) ([]domain.Firmware, error) {
	fs, err := s.repo.ListFirmwares(ctx, limit, offset)
	for i := range fs {
		s.withURL(&fs[i])
	}
	return fs, err
}

// Latest returns the device's hotfix if it has one, however old, else the newest general
// release. "Newest" is by upload, not by comparing version strings.
func (s *Service) Latest(ctx context.Context, sn string) (*domain.Firmware, error) {
	if _, err := s.devices.Get(ctx, sn); err != nil {
		return nil, err
	}
	f, err := s.repo.LatestFirmware(ctx, sn)
	if errors.Is(err, domain.ErrNotFound) {
		f, err = s.repo.LatestFirmware(ctx, "")
	}
	if err != nil {
		return nil, err
	}
	return s.withURL(f), nil
}

func (s *Service) ClearHotfix(ctx context.Context, p domain.Principal, sn string) error {
	if !p.IsAdmin() {
		return domain.ErrForbidden
	}
	if _, err := device.Load(ctx, s.devices, p, sn); err != nil {
		return err
	}
	return s.repo.RetireFirmwares(ctx, sn)
}

func (s *Service) StartOTA(ctx context.Context, p domain.Principal, sn string, firmwareID uint) (*domain.OTAJob, error) {
	if !p.IsAdmin() {
		return nil, domain.ErrForbidden
	}
	if _, err := device.Load(ctx, s.devices, p, sn); err != nil {
		return nil, err
	}
	fw, err := s.repo.GetFirmware(ctx, firmwareID)
	if err != nil {
		return nil, err
	}
	if fw.SN != "" && fw.SN != sn {
		return nil, fmt.Errorf("%w: firmware is a hotfix for another device", domain.ErrInvalid)
	}
	job := &domain.OTAJob{SN: sn, FirmwareID: fw.ID, Filename: fw.Filename, Version: fw.Version,
		State: domain.OTAPending, UpdatedAt: s.now().UTC()}
	if err := s.repo.SaveJob(ctx, job); err != nil {
		return nil, err
	}
	if err := s.pub.PublishFirmware(ctx, sn, fw.Filename); err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrPublish, err)
	}
	return job, nil
}

func (s *Service) Job(ctx context.Context, p domain.Principal, sn string) (*domain.OTAJob, error) {
	if _, err := device.Load(ctx, s.devices, p, sn); err != nil {
		return nil, err
	}
	return s.repo.GetJob(ctx, sn)
}
