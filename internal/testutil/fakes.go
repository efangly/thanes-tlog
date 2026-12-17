// Package testutil holds in-memory fakes of the outbound ports for unit tests.
package testutil

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"foam/internal/domain"
	"foam/internal/port"
)

// ---- devices ----

type DeviceRepo struct {
	mu      sync.Mutex
	M       map[string]*domain.Device
	deleted map[string]string // sn -> tenant of soft-deleted devices
}

func NewDeviceRepo(ds ...domain.Device) *DeviceRepo {
	r := &DeviceRepo{M: map[string]*domain.Device{}, deleted: map[string]string{}}
	for i := range ds {
		d := ds[i]
		r.M[d.SN] = &d
	}
	return r
}

func (r *DeviceRepo) Create(_ context.Context, d *domain.Device) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.M[d.SN]; ok {
		return domain.ErrConflict
	}
	if t, ok := r.deleted[d.SN]; ok && t != d.TenantID {
		return domain.ErrConflict
	}
	delete(r.deleted, d.SN)
	c := *d
	r.M[d.SN] = &c
	return nil
}

func (r *DeviceRepo) Get(_ context.Context, sn string) (*domain.Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.M[sn]
	if !ok {
		return nil, domain.ErrNotFound
	}
	c := *d
	return &c, nil
}

func (r *DeviceRepo) List(_ context.Context, s domain.Scope, limit, offset int) ([]domain.Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.Device
	for _, d := range r.M {
		if s.Allows(d) {
			out = append(out, *d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SN < out[j].SN })
	return out, nil
}

func (r *DeviceRepo) Update(_ context.Context, d *domain.Device) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.M[d.SN]
	if !ok {
		return domain.ErrNotFound
	}
	cur.Name, cur.Location, cur.DepartmentID = d.Name, d.Location, d.DepartmentID
	return nil
}

func (r *DeviceRepo) Delete(_ context.Context, sn string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.M[sn]
	if !ok {
		return domain.ErrNotFound
	}
	r.deleted[sn] = d.TenantID
	delete(r.M, sn)
	return nil
}

func (r *DeviceRepo) with(sn string, f func(*domain.Device)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.M[sn]
	if !ok {
		return domain.ErrNotFound
	}
	f(d)
	return nil
}

func (r *DeviceRepo) TouchStatus(_ context.Context, sn string, st json.RawMessage, fw string, at time.Time) error {
	return r.with(sn, func(d *domain.Device) {
		d.LastStatus, d.LastSeenAt = st, &at
		if fw != "" {
			d.FwVer = fw
		}
	})
}
func (r *DeviceRepo) SetOnline(_ context.Context, sn string, on bool, at time.Time) error {
	return r.with(sn, func(d *domain.Device) { d.Online, d.LastOnlineAt = on, &at })
}
func (r *DeviceRepo) SetSettings(_ context.Context, sn string, s json.RawMessage, rev int, at time.Time) error {
	return r.with(sn, func(d *domain.Device) { d.Settings, d.ServerRev, d.LastSeenAt = s, rev, &at })
}
func (r *DeviceRepo) SetFwVer(_ context.Context, sn, v string) error {
	return r.with(sn, func(d *domain.Device) { d.FwVer = v })
}

// ---- trips ----

type TripRepo struct {
	mu    sync.Mutex
	Trips map[string]*domain.Trip
	Rows  map[string]map[int]domain.Record
	Fail  error // when set, SaveChunk fails
}

func NewTripRepo() *TripRepo {
	return &TripRepo{Trips: map[string]*domain.Trip{}, Rows: map[string]map[int]domain.Record{}}
}

func (r *TripRepo) SaveChunk(_ context.Context, c domain.Chunk) (domain.ChunkResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Fail != nil {
		return domain.ChunkResult{}, r.Fail
	}
	t, ok := r.Trips[c.TripID]
	if !ok {
		t = &domain.Trip{TripID: c.TripID, SN: c.SN, TripDate: c.TripDate, TripNumber: c.TripNumber, LastSeq: -1, AckedUpto: -1, CreatedAt: time.Now()}
		r.Trips[c.TripID] = t
		r.Rows[c.TripID] = map[int]domain.Record{}
	}
	if c.Last && c.To > t.LastSeq {
		t.LastSeq = c.To
	}
	for _, x := range c.Rows {
		if _, dup := r.Rows[c.TripID][x.Seq]; !dup {
			r.Rows[c.TripID][x.Seq] = x
		}
	}
	var seqs []int
	for s := range r.Rows[c.TripID] {
		seqs = append(seqs, s)
	}
	sort.Ints(seqs)
	t.AckedUpto = domain.ContiguousUpto(-1, seqs)
	t.Complete = t.LastSeq >= 0 && t.AckedUpto >= t.LastSeq
	return domain.ChunkResult{Upto: t.AckedUpto, Complete: t.Complete}, nil
}

func (r *TripRepo) GetTrip(_ context.Context, id string) (*domain.Trip, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.Trips[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	c := *t
	return &c, nil
}

func (r *TripRepo) ListTrips(_ context.Context, sn string, _, _ int) ([]domain.Trip, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.Trip
	for _, t := range r.Trips {
		if t.SN == sn {
			out = append(out, *t)
		}
	}
	return out, nil
}

func (r *TripRepo) QueryRecords(_ context.Context, q domain.RecordQuery) ([]domain.Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	want := map[string]bool{}
	for _, e := range q.Events {
		want[e] = true
	}
	var out []domain.Record
	for id, rows := range r.Rows {
		if q.TripID != "" && id != q.TripID {
			continue
		}
		for _, x := range rows {
			if q.TripID == "" && x.SN != q.SN {
				continue
			}
			if len(want) > 0 && !want[x.Event] {
				continue
			}
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

// ---- status / config / firmware ----

type StatusRepo struct{ N int }

func (r *StatusRepo) Append(context.Context, string, time.Time, json.RawMessage) error {
	r.N++
	return nil
}

type ConfigRepo struct {
	mu   sync.Mutex
	Rows []domain.DeviceConfig
}

func (r *ConfigRepo) Create(_ context.Context, c *domain.DeviceConfig, merge func(domain.DeviceConfig) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rev, latest := 0, -1
	for i, x := range r.Rows {
		if x.SN == c.SN && x.Rev > rev {
			rev, latest = x.Rev, i
		}
	}
	if latest >= 0 && r.Rows[latest].State == domain.ConfigPending {
		if err := merge(r.Rows[latest]); err != nil {
			return err
		}
		r.Rows[latest].State = domain.ConfigSuperseded
	}
	c.Rev = rev + 1
	c.ID = uint(len(r.Rows) + 1)
	r.Rows = append(r.Rows, *c)
	return nil
}
func (r *ConfigRepo) List(_ context.Context, sn string, limit int) ([]domain.DeviceConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.DeviceConfig
	for _, x := range r.Rows {
		if x.SN == sn {
			out = append(out, x)
		}
	}
	return out, nil
}
func (r *ConfigRepo) ApplyState(_ context.Context, sn string, st domain.ConfigState, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.Rows {
		if r.Rows[i].SN == sn && r.Rows[i].Rev == st.Rev {
			r.Rows[i].State, r.Rows[i].AppliedAt = st.State, &at
		}
	}
	return nil
}

type FirmwareRepo struct {
	mu   sync.Mutex
	FW   map[uint]domain.Firmware
	Jobs map[string]domain.OTAJob
	next uint
}

func NewFirmwareRepo() *FirmwareRepo {
	return &FirmwareRepo{FW: map[uint]domain.Firmware{}, Jobs: map[string]domain.OTAJob{}}
}
func (r *FirmwareRepo) CreateFirmware(_ context.Context, f *domain.Firmware) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.FW {
		if x.Filename == f.Filename {
			return domain.ErrConflict
		}
	}
	r.next++
	f.ID = r.next
	r.FW[f.ID] = *f
	return nil
}
func (r *FirmwareRepo) GetFirmware(_ context.Context, id uint) (*domain.Firmware, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.FW[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &f, nil
}
func (r *FirmwareRepo) ListFirmwares(context.Context, int, int) ([]domain.Firmware, error) {
	return nil, nil
}
func (r *FirmwareRepo) LatestFirmware(_ context.Context, sn string) (*domain.Firmware, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *domain.Firmware
	for _, f := range r.FW {
		if f.SN == sn && !f.Retired && (best == nil || f.ID > best.ID) {
			best = &f
		}
	}
	if best == nil {
		return nil, domain.ErrNotFound
	}
	return best, nil
}
func (r *FirmwareRepo) RetireFirmwares(_ context.Context, sn string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, f := range r.FW {
		if f.SN == sn {
			f.Retired = true
			r.FW[id] = f
		}
	}
	return nil
}
func (r *FirmwareRepo) SaveJob(_ context.Context, j *domain.OTAJob) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Jobs[j.SN] = *j
	return nil
}
func (r *FirmwareRepo) GetJob(_ context.Context, sn string) (*domain.OTAJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.Jobs[sn]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &j, nil
}

func (r *FirmwareRepo) JobsByFirmware(_ context.Context, id uint) ([]domain.OTAJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.OTAJob
	for _, j := range r.Jobs {
		if j.FirmwareID == id {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].SN < out[b].SN })
	return out, nil
}
func (r *FirmwareRepo) DeleteFirmware(_ context.Context, id uint) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.FW, id)
	return nil
}

// ---- file store ----

type FileStore struct {
	mu    sync.Mutex
	Files map[string][]byte
}

func NewFileStore() *FileStore { return &FileStore{Files: map[string][]byte{}} }

var _ port.FileStore = (*FileStore)(nil)

func (s *FileStore) Put(_ context.Context, name string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.Files[name]; ok {
		return domain.ErrConflict
	}
	s.Files[name] = append([]byte(nil), data...)
	return nil
}
func (s *FileStore) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.Files, name)
	return nil
}
func (s *FileStore) URL(name string) string { return "https://files.test/fw/" + name }

// ---- publisher / bus / secrets ----

type Msg struct {
	Kind, SN, Body string
	Upto           int
}

type Publisher struct {
	mu   sync.Mutex
	Sent []Msg
	Err  error
}

func (p *Publisher) add(m Msg) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Err != nil {
		return p.Err
	}
	p.Sent = append(p.Sent, m)
	return nil
}
func (p *Publisher) PublishAck(_ context.Context, sn, trip string, upto int) error {
	return p.add(Msg{Kind: "ack", SN: sn, Body: trip, Upto: upto})
}
func (p *Publisher) PublishConfig(_ context.Context, sn string, doc []byte) error {
	return p.add(Msg{Kind: "config", SN: sn, Body: string(doc)})
}
func (p *Publisher) PublishFirmware(_ context.Context, sn, f string) error {
	return p.add(Msg{Kind: "firmware", SN: sn, Body: f})
}

type Bus struct {
	mu     sync.Mutex
	Events []port.Event
}

func (b *Bus) Publish(e port.Event) { b.mu.Lock(); b.Events = append(b.Events, e); b.mu.Unlock() }
func (b *Bus) Subscribe(func(port.Event) bool) (<-chan port.Event, func()) {
	return make(chan port.Event), func() {}
}

// PlainBox "encrypts" by prefixing, so tests can check passwords are not stored raw.
type PlainBox struct{}

func (PlainBox) Encrypt(s string) (string, error) { return "enc:" + s, nil }
func (PlainBox) Decrypt(s string) (string, error) { return s[4:], nil }
