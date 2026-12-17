package http

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/gofiber/fiber/v3"

	"foam/internal/domain"
)

// ---- devices ----

func (s *Server) registerDevice(c fiber.Ctx) error {
	var in struct {
		SN           string `json:"sn"`
		Name         string `json:"name"`
		Location     string `json:"location"`
		DepartmentID string `json:"department_id"`
	}
	if err := bind(c, &in); err != nil {
		return err
	}
	d, err := s.Devices.Register(c.Context(), principal(c), domain.Device{SN: in.SN, Name: in.Name,
		Location: in.Location, DepartmentID: in.DepartmentID})
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(toDeviceDTO(*d))
}

func (s *Server) listDevices(c fiber.Ctx) error {
	limit, offset := page(c)
	ds, err := s.Devices.List(c.Context(), principal(c), limit, offset)
	if err != nil {
		return err
	}
	return c.JSON(mapSlice(ds, toDeviceDTO))
}

func (s *Server) getDevice(c fiber.Ctx) error {
	d, err := s.Devices.Get(c.Context(), principal(c), c.Params("sn"))
	if err != nil {
		return err
	}
	return c.JSON(toDeviceDTO(*d))
}

func (s *Server) updateDevice(c fiber.Ctx) error {
	var in struct {
		Name         *string `json:"name"`
		Location     *string `json:"location"`
		DepartmentID *string `json:"department_id"`
	}
	if err := bind(c, &in); err != nil {
		return err
	}
	d, err := s.Devices.Update(c.Context(), principal(c), c.Params("sn"), in.Name, in.Location, in.DepartmentID)
	if err != nil {
		return err
	}
	return c.JSON(toDeviceDTO(*d))
}

func (s *Server) deleteDevice(c fiber.Ctx) error {
	if err := s.Devices.Delete(c.Context(), principal(c), c.Params("sn")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// ---- config ----

// getConfig returns the device's last reported settings (incl. editable / trip_locked).
func (s *Server) getConfig(c fiber.Ctx) error {
	d, err := s.Devices.Get(c.Context(), principal(c), c.Params("sn"))
	if err != nil {
		return err
	}
	var settings any
	if len(d.Settings) > 0 {
		_ = json.Unmarshal(d.Settings, &settings)
	}
	return c.JSON(fiber.Map{"sn": d.SN, "server_rev": d.ServerRev, "settings": settings})
}

func (s *Server) pushConfig(c fiber.Ctx) error {
	var req domain.ConfigRequest
	if err := bind(c, &req); err != nil {
		return err
	}
	row, err := s.Configs.Push(c.Context(), principal(c), c.Params("sn"), req)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusAccepted).JSON(toConfigDTO(*row))
}

func (s *Server) configHistory(c fiber.Ctx) error {
	limit, _ := page(c)
	rows, err := s.Configs.History(c.Context(), principal(c), c.Params("sn"), limit)
	if err != nil {
		return err
	}
	return c.JSON(mapSlice(rows, toConfigDTO))
}

// ---- trips / temp / events ----

func (s *Server) listTrips(c fiber.Ctx) error {
	limit, offset := page(c)
	ts, err := s.Trips.Trips(c.Context(), principal(c), c.Params("sn"), limit, offset)
	if err != nil {
		return err
	}
	return c.JSON(mapSlice(ts, toTripDTO))
}

func (s *Server) getTrip(c fiber.Ctx) error {
	t, err := s.Trips.Trip(c.Context(), principal(c), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(toTripDTO(*t))
}

func (s *Server) tripRecords(c fiber.Ctx) error {
	q, err := recordQuery(c)
	if err != nil {
		return err
	}
	q.TripID = c.Params("id")
	rs, err := s.Trips.Records(c.Context(), principal(c), q)
	if err != nil {
		return err
	}
	return c.JSON(mapSlice(rs, toRecordDTO))
}

func (s *Server) deviceRecords(c fiber.Ctx) error {
	q, err := recordQuery(c)
	if err != nil {
		return err
	}
	q.SN = c.Params("sn")
	rs, err := s.Trips.Records(c.Context(), principal(c), q)
	if err != nil {
		return err
	}
	return c.JSON(mapSlice(rs, toRecordDTO))
}

func (s *Server) deviceEvents(c fiber.Ctx) error {
	q, err := recordQuery(c)
	if err != nil {
		return err
	}
	q.SN = c.Params("sn")
	rs, err := s.Trips.Events(c.Context(), principal(c), q)
	if err != nil {
		return err
	}
	return c.JSON(mapSlice(rs, toRecordDTO))
}

// ---- firmware / OTA ----

func (s *Server) createFirmware(c fiber.Ctx) error {
	var in struct {
		Filename string `json:"filename"`
		Version  string `json:"version"`
		SHA256   string `json:"sha256"`
		SN       string `json:"sn"`
	}
	if err := bind(c, &in); err != nil {
		return err
	}
	f, err := s.Firmware.Create(c.Context(), principal(c), domain.Firmware{Filename: in.Filename, Version: in.Version, SHA256: in.SHA256, SN: in.SN})
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(toFirmwareDTO(*f))
}

func (s *Server) listFirmwares(c fiber.Ctx) error {
	limit, offset := page(c)
	fs, err := s.Firmware.List(c.Context(), principal(c), limit, offset)
	if err != nil {
		return err
	}
	return c.JSON(mapSlice(fs, toFirmwareDTO))
}

// uploadFirmware takes multipart `file`, `version` and, for a hotfix, `sn`. The server's
// body limit (4 MB) covers the 3 MB app slot of the box.
func (s *Server) uploadFirmware(c fiber.Ctx) error {
	fh, err := c.FormFile("file")
	if err != nil {
		return fmt.Errorf("%w: multipart field \"file\" is required", domain.ErrInvalid)
	}
	src, err := fh.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	data, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	p := principal(c)
	f, err := s.Firmware.Upload(c.Context(), p, domain.Firmware{Filename: fh.Filename,
		Version: strings.Clone(strings.TrimSpace(c.FormValue("version"))),
		SN:      strings.Clone(strings.TrimSpace(c.FormValue("sn")))}, data)
	if err != nil {
		return err
	}
	s.Log.Info("firmware uploaded", "file", f.Filename, "version", f.Version, "sn", f.SN, "user", p.Subject)
	return c.Status(fiber.StatusCreated).JSON(toFirmwareDTO(*f))
}

func (s *Server) deleteFirmware(c fiber.Ctx) error {
	id, err := parseUint(c.Params("id"))
	if err != nil {
		return err
	}
	p := principal(c)
	if err := s.Firmware.Delete(c.Context(), p, id); err != nil {
		return err
	}
	s.Log.Info("firmware deleted", "id", id, "user", p.Subject)
	return c.SendStatus(fiber.StatusNoContent)
}

// latestFirmware is public: boxes have no user token.
func (s *Server) latestFirmware(c fiber.Ctx) error {
	f, err := s.Firmware.Latest(c.Context(), c.Params("sn"))
	if err != nil {
		return err
	}
	return c.JSON(toFirmwareDTO(*f))
}

func (s *Server) clearHotfix(c fiber.Ctx) error {
	if err := s.Firmware.ClearHotfix(c.Context(), principal(c), c.Params("sn")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) startOTA(c fiber.Ctx) error {
	var in struct {
		FirmwareID uint `json:"firmware_id"`
	}
	if err := bind(c, &in); err != nil {
		return err
	}
	// Cloned: fiber reuses the buffer behind params, and the job keeps the sn.
	j, err := s.Firmware.StartOTA(c.Context(), principal(c), strings.Clone(c.Params("sn")), in.FirmwareID)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusAccepted).JSON(toOTADTO(*j))
}

func (s *Server) getOTA(c fiber.Ctx) error {
	j, err := s.Firmware.Job(c.Context(), principal(c), c.Params("sn"))
	if err != nil {
		return err
	}
	return c.JSON(toOTADTO(*j))
}
