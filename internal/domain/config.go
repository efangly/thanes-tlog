package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	ConfigPending = "pending"
	ConfigOK      = "ok"
	ConfigPartial = "partial"
	ConfigRefused = "refused"
)

// WifiNetwork is one Wi-Fi slot entry sent in `wifi.add`.
type WifiNetwork struct {
	Slot    *int   `json:"slot,omitempty"`
	SSID    string `json:"ssid"`
	Pass    string `json:"pass"`
	DHCP    bool   `json:"dhcp"`
	IP      string `json:"ip,omitempty"`
	Gateway string `json:"gateway,omitempty"`
	Subnet  string `json:"subnet,omitempty"`
	DNS     string `json:"dns,omitempty"`
}

// Validate checks protocol rules for a Wi-Fi entry.
func (w WifiNetwork) Validate() error {
	if w.SSID == "" {
		return fmt.Errorf("%w: wifi ssid is required", ErrInvalid)
	}
	if w.Slot != nil && (*w.Slot < 1 || *w.Slot > 5) {
		return fmt.Errorf("%w: wifi slot must be 1..5", ErrInvalid)
	}
	if !w.DHCP && (w.IP == "" || w.Gateway == "" || w.Subnet == "" || w.DNS == "") {
		return fmt.Errorf("%w: static wifi needs ip, gateway, subnet, dns", ErrInvalid)
	}
	return nil
}

// WifiChange is the `wifi` object of a config document. Del items are a slot
// number or an SSID string.
type WifiChange struct {
	Add []WifiNetwork `json:"add,omitempty"`
	Del []any         `json:"del,omitempty"`
}

// ConfigRequest is what a user asks to change.
type ConfigRequest struct {
	Config  map[string]any `json:"config,omitempty"`
	Wifi    *WifiChange    `json:"wifi,omitempty"`
	OTABase *string        `json:"ota_base,omitempty"`
}

// DeviceConfig is a config document pushed to a device (one rev).
type DeviceConfig struct {
	ID        uint
	SN        string
	Rev       int
	Config    json.RawMessage
	Wifi      json.RawMessage // passwords encrypted at rest
	OTABase   string
	State     string
	Errors    json.RawMessage
	Applied   json.RawMessage
	CreatedBy string
	CreatedAt time.Time
	AppliedAt *time.Time
}

// ConfigState is the device's `config/state` reply.
type ConfigState struct {
	Rev     int
	Applied json.RawMessage
	Errors  json.RawMessage
	State   string
}

// EditableFields reads `editable` / `trip_locked` from a device `settings` payload.
func EditableFields(settings json.RawMessage) (editable, tripLocked map[string]bool, err error) {
	var s struct {
		Editable   []string `json:"editable"`
		TripLocked []string `json:"trip_locked"`
	}
	if len(settings) == 0 {
		return nil, nil, fmt.Errorf("%w: device has not reported its settings yet", ErrConflict)
	}
	if err = json.Unmarshal(settings, &s); err != nil {
		return nil, nil, fmt.Errorf("%w: bad settings payload", ErrConflict)
	}
	editable, tripLocked = map[string]bool{}, map[string]bool{}
	for _, f := range s.Editable {
		editable[f] = true
	}
	for _, f := range s.TripLocked {
		tripLocked[f] = true
	}
	return editable, tripLocked, nil
}
