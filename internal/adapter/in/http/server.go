// Package http is the inbound REST/SSE adapter built on Fiber.
package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/recover"

	"foam/internal/domain"
	"foam/internal/port"
)

type Deps struct {
	// BasePath prefixes every route (e.g. "/tlog" behind an ingress); "" for none.
	BasePath string

	Devices  port.DeviceService
	Configs  port.ConfigService
	Trips    port.TripService
	Firmware port.FirmwareService
	Bus      port.EventBus
	Verifier port.TokenVerifier
	Ready    func() error // readiness probe (db + mqtt)
	Log      *slog.Logger
}

type Server struct {
	Deps
	app *fiber.App
}

const principalKey = "principal"

func New(d Deps) *Server {
	s := &Server{Deps: d}
	s.app = fiber.New(fiber.Config{
		ErrorHandler: s.errorHandler,
		ReadTimeout:  15 * time.Second,
		IdleTimeout:  120 * time.Second,
		// no WriteTimeout: SSE streams are long-lived
	})
	s.routes()
	return s
}

// App exposes the fiber app (for tests).
func (s *Server) App() *fiber.App { return s.app }

func (s *Server) Listen(addr string) error {
	return s.app.Listen(addr, fiber.ListenConfig{DisableStartupMessage: true})
}

// Shutdown stops accepting requests. SSE streams never finish on their own, so
// waiting is bounded to let the caller go on and drain the MQTT queues.
func (s *Server) Shutdown() error { return s.app.ShutdownWithTimeout(10 * time.Second) }

func (s *Server) routes() {
	// A panic becomes a 500 (logged by errorHandler) instead of ending the process.
	s.app.Use(recover.New())
	// Any origin, like the sibling APIs: callers authenticate with a bearer token,
	// never cookies. Must come before auth, which would reject preflight requests.
	s.app.Use(cors.New(cors.Config{
		AllowHeaders: []string{fiber.HeaderAuthorization, fiber.HeaderContentType},
	}))

	root := s.app.Group(s.BasePath)
	root.Get("/healthz", func(c fiber.Ctx) error { return c.SendString("ok") })
	root.Get("/readyz", func(c fiber.Ctx) error {
		if s.Ready != nil {
			if err := s.Ready(); err != nil {
				return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
			}
		}
		return c.SendString("ready")
	})

	// Public, so it has to be registered before the group that adds auth.
	root.Get("/api/v1/devices/:sn/firmware/latest", s.latestFirmware)

	api := root.Group("/api/v1", s.auth)

	api.Post("/devices", s.registerDevice)
	api.Get("/devices", s.listDevices)
	api.Get("/devices/:sn", s.getDevice)
	api.Patch("/devices/:sn", s.updateDevice)
	api.Delete("/devices/:sn", s.deleteDevice)

	api.Get("/devices/:sn/config", s.getConfig)
	api.Post("/devices/:sn/config", s.pushConfig)
	api.Get("/devices/:sn/config/history", s.configHistory)

	api.Get("/devices/:sn/trips", s.listTrips)
	api.Post("/devices/:sn/trips/upload", s.uploadTrip)
	api.Get("/devices/:sn/records", s.deviceRecords)
	api.Get("/devices/:sn/events", s.deviceEvents)
	api.Get("/trips/:id", s.getTrip)
	api.Get("/trips/:id/records", s.tripRecords)

	api.Post("/firmwares", s.createFirmware)
	api.Get("/firmwares", s.listFirmwares)
	api.Post("/firmwares/upload", s.uploadFirmware)
	api.Delete("/firmwares/:id", s.deleteFirmware)
	api.Delete("/devices/:sn/firmware/hotfix", s.clearHotfix)
	api.Post("/devices/:sn/ota", s.startOTA)
	api.Get("/devices/:sn/ota", s.getOTA)

	api.Get("/stream", s.stream)
}

// auth requires a valid bearer token and stores the Principal.
func (s *Server) auth(c fiber.Ctx) error {
	h := c.Get(fiber.HeaderAuthorization)
	const pfx = "Bearer "
	if len(h) <= len(pfx) || !strings.EqualFold(h[:len(pfx)], pfx) {
		return domain.ErrUnauthorized
	}
	p, err := s.Verifier.Verify(c.Context(), h[len(pfx):])
	if errors.Is(err, domain.ErrForbidden) {
		return domain.ErrForbidden
	}
	if err != nil {
		return domain.ErrUnauthorized
	}
	c.Locals(principalKey, *p)
	return c.Next()
}

func principal(c fiber.Ctx) domain.Principal {
	p, _ := c.Locals(principalKey).(domain.Principal)
	return p
}

func (s *Server) errorHandler(c fiber.Ctx, err error) error {
	code, msg := fiber.StatusInternalServerError, "internal error"
	var fe *fiber.Error
	switch {
	case errors.As(err, &fe):
		code, msg = fe.Code, fe.Message
	case errors.Is(err, domain.ErrUnauthorized):
		code, msg = fiber.StatusUnauthorized, "unauthorized"
	case errors.Is(err, domain.ErrForbidden):
		code, msg = fiber.StatusForbidden, "forbidden"
	case errors.Is(err, domain.ErrNotFound):
		code, msg = fiber.StatusNotFound, "not found"
	case errors.Is(err, domain.ErrInvalid):
		code, msg = fiber.StatusBadRequest, err.Error()
	case errors.Is(err, domain.ErrConflict):
		code, msg = fiber.StatusConflict, err.Error()
	case errors.Is(err, domain.ErrPublish):
		code, msg = fiber.StatusBadGateway, "could not deliver to device broker"
	case errors.Is(err, domain.ErrNoStorage):
		code, msg = fiber.StatusServiceUnavailable, err.Error()
	case errors.Is(err, domain.ErrStorage):
		s.Log.Error("file storage", "path", c.Path(), "err", err)
		code, msg = fiber.StatusBadGateway, "could not reach file storage"
	default:
		s.Log.Error("request failed", "path", c.Path(), "err", err)
	}
	if code == fiber.StatusUnauthorized {
		c.Set(fiber.HeaderWWWAuthenticate, `Bearer`)
	}
	return c.Status(code).JSON(fiber.Map{"error": msg})
}

// ---- request helpers ----

// bind decodes JSON strictly (unknown fields are a 400, which catches typos in config keys).
func bind(c fiber.Ctx, v any) error {
	dec := json.NewDecoder(bytes.NewReader(c.Body()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return domain.ErrInvalid
	}
	return nil
}

func page(c fiber.Ctx) (limit, offset int) {
	limit = fiber.Query[int](c, "limit", 100)
	if limit < 1 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	offset = fiber.Query[int](c, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	return
}

func timeQuery(c fiber.Ctx, name string) (*time.Time, error) {
	v := c.Query(name)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, domain.ErrInvalid
	}
	return &t, nil
}

func recordQuery(c fiber.Ctx) (domain.RecordQuery, error) {
	from, err := timeQuery(c, "from")
	if err != nil {
		return domain.RecordQuery{}, err
	}
	to, err := timeQuery(c, "to")
	if err != nil {
		return domain.RecordQuery{}, err
	}
	limit, offset := page(c)
	q := domain.RecordQuery{From: from, To: to, Limit: limit, Offset: offset}
	if v := c.Query("type"); v != "" {
		q.Events = strings.Split(v, ",")
	}
	return q, nil
}

func parseUint(s string) (uint, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, domain.ErrInvalid
	}
	return uint(n), nil
}
