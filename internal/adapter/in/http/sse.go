package http

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"foam/internal/domain"
	"foam/internal/port"
)

// stream is Server-Sent Events: each frame is `event: <kind>` + `data: {sn,time,payload}`.
// Only events of devices inside the caller's tenant/department scope are sent.
// Optional filters: ?sn=<sn>&kind=status,online,alarm,config,ota
func (s *Server) stream(c fiber.Ctx) error {
	scope := domain.ScopeOf(principal(c))
	sn := c.Query("sn")
	kinds := map[string]bool{}
	for _, k := range strings.Split(c.Query("kind"), ",") {
		if k != "" {
			kinds[k] = true
		}
	}
	ch, cancel := s.Bus.Subscribe(func(e port.Event) bool {
		if !scope.AllowsDept(e.TenantID, e.DepartmentID) {
			return false
		}
		if sn != "" && e.SN != sn {
			return false
		}
		return len(kinds) == 0 || kinds[e.Kind]
	})

	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")
	c.Set("X-Accel-Buffering", "no")

	return c.SendStreamWriter(func(w *bufio.Writer) {
		defer cancel()
		fmt.Fprint(w, ": connected\n\n")
		if w.Flush() != nil {
			return
		}
		keepalive := time.NewTicker(15 * time.Second)
		defer keepalive.Stop()
		for {
			select {
			case e, ok := <-ch:
				if !ok {
					return
				}
				b, _ := json.Marshal(map[string]any{"sn": e.SN, "time": e.Time, "payload": e.Payload})
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Kind, b)
			case <-keepalive.C:
				fmt.Fprint(w, ": ping\n\n")
			}
			if w.Flush() != nil { // client went away
				return
			}
		}
	})
}
