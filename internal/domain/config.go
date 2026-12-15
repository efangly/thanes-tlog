package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

const (
	ConfigPending = "pending"
	ConfigOK      = "ok"
	ConfigPartial = "partial"
	ConfigRefused = "refused"
	// ConfigSuperseded marks a rev the device had not answered when a newer rev
	// took over its changes.
	ConfigSuperseded = "superseded"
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

// MergePending folds a rev the device has not answered into the next one. The
// broker retains a single document per device, so without this the older
// changes would never arrive. next wins wherever both touch the same thing.
// Wi-Fi passwords stay in their stored (encrypted) form.
func MergePending(next *DeviceConfig, pending DeviceConfig) error {
	var oldCfg, newCfg map[string]json.RawMessage
	if err := unmarshalStored(pending.Config, &oldCfg); err != nil {
		return err
	}
	if err := unmarshalStored(next.Config, &newCfg); err != nil {
		return err
	}
	if len(oldCfg) > 0 {
		for k, v := range newCfg {
			oldCfg[k] = v
		}
		raw, err := json.Marshal(oldCfg)
		if err != nil {
			return err
		}
		next.Config = raw
	}

	var oldWifi, newWifi WifiChange
	if err := unmarshalStored(pending.Wifi, &oldWifi); err != nil {
		return err
	}
	if err := unmarshalStored(next.Wifi, &newWifi); err != nil {
		return err
	}
	if merged := mergeWifi(oldWifi, newWifi); len(merged.Add) > 0 || len(merged.Del) > 0 {
		raw, err := json.Marshal(merged)
		if err != nil {
			return err
		}
		next.Wifi = raw
	}

	if next.OTABase == "" {
		next.OTABase = pending.OTABase
	}
	return nil
}

func unmarshalStored(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("read stored config: %w", err)
	}
	return nil
}

func mergeWifi(old, next WifiChange) WifiChange {
	var out WifiChange
	for _, w := range old.Add {
		replaced := slices.ContainsFunc(next.Add, func(n WifiNetwork) bool {
			return n.SSID == w.SSID || (n.Slot != nil && w.Slot != nil && *n.Slot == *w.Slot)
		})
		deleted := slices.ContainsFunc(next.Del, func(d any) bool { return delMatches(d, w) })
		if !replaced && !deleted {
			out.Add = append(out.Add, w)
		}
	}
	for _, d := range old.Del {
		readded := slices.ContainsFunc(next.Add, func(n WifiNetwork) bool { return delMatches(d, n) })
		if !readded && !slices.Contains(next.Del, d) {
			out.Del = append(out.Del, d)
		}
	}
	out.Add = append(out.Add, next.Add...)
	out.Del = append(out.Del, next.Del...)
	return out
}

// delMatches reports whether a `wifi.del` item (slot number or SSID, as decoded
// from JSON) names w.
func delMatches(d any, w WifiNetwork) bool {
	switch v := d.(type) {
	case string:
		return v == w.SSID
	case float64:
		return w.Slot != nil && float64(*w.Slot) == v
	}
	return false
}
