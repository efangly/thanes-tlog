package http

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"foam/internal/domain"
)

// csvColumns is the header of the file the mobile app builds from a trip it
// read over BLE (mCOLD docs/app/ble-protocol.md §6).
var csvColumns = []string{"trip_id", "trip_date", "trip_number", "seq", "sn", "timestamp", "utc", "event",
	"temp", "tempmin", "tempmax", "alarm", "timeok", "gnssstate", "latitude", "longitude", "motion",
	"battery", "internet", "detail"}

// maxUploadRows bounds one request; the app sends a long trip in batches of 500.
const maxUploadRows = 5_000

// parseTripCSV turns one batch of a trip (consecutive rows) into a chunk. The
// batch that ends with TRIP_STOP is the final one. `timestamp` (local text) and
// `detail` are for people and are not stored.
func parseTripCSV(sn string, body []byte) (domain.Chunk, error) {
	var c domain.Chunk
	bad := func(line int, format string, args ...any) (domain.Chunk, error) {
		return domain.Chunk{}, fmt.Errorf("%w: csv line %d: %s", domain.ErrInvalid, line, fmt.Sprintf(format, args...))
	}
	r := csv.NewReader(bytes.NewReader(body))
	r.FieldsPerRecord = len(csvColumns)

	head, err := r.Read()
	if err != nil {
		return bad(1, "no header")
	}
	for i, name := range csvColumns {
		if head[i] != name {
			return bad(1, "column %d must be %q", i+1, name)
		}
	}

	for line := 2; ; line++ {
		f, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return bad(line, "%v", err)
		}
		col := func(name string) string {
			for i, n := range csvColumns {
				if n == name {
					return f[i]
				}
			}
			return ""
		}
		if len(c.Rows) >= maxUploadRows {
			return bad(line, "too many rows")
		}
		if col("sn") != sn {
			return bad(line, "sn does not match the device")
		}
		if c.TripID == "" {
			id, err := uuid.Parse(col("trip_id"))
			if err != nil {
				return bad(line, "trip_id is not a uuid")
			}
			n, err := strconv.Atoi(col("trip_number"))
			if err != nil || n < 0 {
				return bad(line, "trip_number")
			}
			c.SN, c.TripID, c.TripDate, c.TripNumber = sn, id.String(), col("trip_date"), n
		} else if id, err := uuid.Parse(col("trip_id")); err != nil || id.String() != c.TripID {
			return bad(line, "more than one trip_id")
		}

		rec := domain.Record{SN: sn, TripID: c.TripID, Event: col("event"), Alarm: col("alarm"),
			GnssState: col("gnssstate"), Internet: col("internet")}
		if rec.Seq, err = strconv.Atoi(col("seq")); err != nil || rec.Seq < 0 ||
			(len(c.Rows) > 0 && rec.Seq != c.Rows[len(c.Rows)-1].Seq+1) {
			return bad(line, "seq must be consecutive")
		}
		if (rec.Seq == 0) != (rec.Event == "TRIP_START") {
			return bad(line, "TRIP_START is row 0 and only row 0")
		}
		if len(c.Rows) > 0 && c.Rows[len(c.Rows)-1].Event == "TRIP_STOP" {
			return bad(line, "no rows after TRIP_STOP")
		}
		if rec.Event == "" {
			return bad(line, "event is empty")
		}
		for name, dst := range map[string]**float64{"temp": &rec.Temp, "tempmin": &rec.TempMin,
			"tempmax": &rec.TempMax, "latitude": &rec.Latitude, "longitude": &rec.Longitude, "battery": &rec.Battery} {
			if v := col(name); v != "" {
				x, err := strconv.ParseFloat(v, 64)
				if err != nil {
					return bad(line, "%s is not a number", name)
				}
				*dst = &x
			}
		}
		if v := col("motion"); v != "" {
			if rec.Motion, err = strconv.Atoi(v); err != nil {
				return bad(line, "motion is not a number")
			}
		}
		if rec.TimeOK, err = strconv.ParseBool(col("timeok")); err != nil {
			return bad(line, "timeok")
		}
		if rec.TimeOK {
			utc, err := strconv.ParseInt(col("utc"), 10, 64)
			if err != nil || utc <= 0 {
				return bad(line, "utc is required when timeok")
			}
			rec.TS = time.Unix(utc, 0).UTC()
		}
		c.Rows = append(c.Rows, rec)
	}

	n := len(c.Rows)
	if n == 0 {
		return bad(2, "no rows")
	}
	c.From, c.To = c.Rows[0].Seq, c.Rows[n-1].Seq
	c.Last = c.Rows[n-1].Event == "TRIP_STOP"
	return c, nil
}

// uploadTrip stores (a batch of) a trip the app carried from a box without Wi-Fi. Any user
// who can see the device may do it: the person holding the box does.
func (s *Server) uploadTrip(c fiber.Ctx) error {
	sn := c.Params("sn")
	chunk, err := parseTripCSV(sn, c.Body())
	if err != nil {
		return err
	}
	p := principal(c)
	trip, err := s.Trips.Upload(c.Context(), p, chunk)
	if err != nil {
		return err
	}
	s.Log.Info("trip uploaded by app", "sn", sn, "trip", chunk.TripID, "rows", len(chunk.Rows), "user", p.Subject)
	return c.JSON(toTripDTO(*trip))
}
