// Package firmware manages firmware metadata and OTA jobs.
package firmware

import (
	"context"
	"fmt"
	"path"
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
	now     func() time.Time
}

func New(d port.DeviceRepo, r port.FirmwareRepo, pub port.Publisher) *Service {
	return &Service{devices: d, repo: r, pub: pub, now: time.Now}
}

var _ port.FirmwareService = (*Service)(nil)

func (s *Service) Create(ctx context.Context, p domain.Principal, f domain.Firmware) (*domain.Firmware, error) {
	if !p.IsAdmin() {
		return nil, domain.ErrForbidden
	}
	// The topic carries the filename only; reject anything path-like.
	if f.Filename == "" || path.Base(f.Filename) != f.Filename || strings.ContainsAny(f.Filename, " \\") {
		return nil, fmt.Errorf("%w: filename must be a bare file name", domain.ErrInvalid)
	}
	if f.Version == "" {
		return nil, fmt.Errorf("%w: version is required", domain.ErrInvalid)
	}
	f.UploadedAt = s.now().UTC()
	if err := s.repo.CreateFirmware(ctx, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

func (s *Service) List(ctx context.Context, p domain.Principal, limit, offset int) ([]domain.Firmware, error) {
	return s.repo.ListFirmwares(ctx, limit, offset)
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
