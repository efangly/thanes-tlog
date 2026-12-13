// Package device implements device registration and scoped lookup.
package device

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"foam/internal/domain"
	"foam/internal/port"
)

type Service struct {
	repo port.DeviceRepo
	now  func() time.Time
}

func New(repo port.DeviceRepo) *Service { return &Service{repo: repo, now: time.Now} }

var _ port.DeviceService = (*Service)(nil)

// Load fetches a device and hides it (ErrNotFound) when outside the caller's scope.
func Load(ctx context.Context, repo port.DeviceRepo, p domain.Principal, sn string) (*domain.Device, error) {
	d, err := repo.Get(ctx, sn)
	if err != nil {
		return nil, err
	}
	if !domain.ScopeOf(p).Allows(d) {
		return nil, domain.ErrNotFound
	}
	return d, nil
}

func (s *Service) Register(ctx context.Context, p domain.Principal, d domain.Device) (*domain.Device, error) {
	if !p.IsAdmin() {
		return nil, domain.ErrForbidden
	}
	d.SN = strings.TrimSpace(d.SN)
	if d.SN == "" || strings.ContainsAny(d.SN, "/+#") {
		return nil, fmt.Errorf("%w: sn is required and must not contain / + #", domain.ErrInvalid)
	}
	if d.DepartmentID == "" {
		return nil, fmt.Errorf("%w: department_id is required", domain.ErrInvalid)
	}
	d.TenantID = p.TenantID // an admin can only register into their own tenant
	d.CreatedAt = s.now()
	if err := s.repo.Create(ctx, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *Service) Get(ctx context.Context, p domain.Principal, sn string) (*domain.Device, error) {
	return Load(ctx, s.repo, p, sn)
}

func (s *Service) List(ctx context.Context, p domain.Principal, limit, offset int) ([]domain.Device, error) {
	return s.repo.List(ctx, domain.ScopeOf(p), limit, offset)
}

func (s *Service) Update(ctx context.Context, p domain.Principal, sn string, name, location, dept *string) (*domain.Device, error) {
	if !p.IsAdmin() {
		return nil, domain.ErrForbidden
	}
	d, err := Load(ctx, s.repo, p, sn)
	if err != nil {
		return nil, err
	}
	if name != nil {
		d.Name = *name
	}
	if location != nil {
		d.Location = *location
	}
	if dept != nil {
		if *dept == "" {
			return nil, fmt.Errorf("%w: department_id must not be empty", domain.ErrInvalid)
		}
		d.DepartmentID = *dept
	}
	if err := s.repo.Update(ctx, d); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Service) Delete(ctx context.Context, p domain.Principal, sn string) error {
	if !p.IsAdmin() {
		return domain.ErrForbidden
	}
	if _, err := Load(ctx, s.repo, p, sn); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return err
		}
		return err
	}
	return s.repo.Delete(ctx, sn)
}
