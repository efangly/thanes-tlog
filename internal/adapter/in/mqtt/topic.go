// Package mqtt is the inbound MQTT adapter: it parses device topics/payloads and
// calls the Ingest port.
package mqtt

import "strings"

// Kind is the message type after mcold/<sn>/.
type Kind string

const (
	KindRec         Kind = "rec"
	KindStatus      Kind = "status"
	KindOnline      Kind = "online"
	KindSettings    Kind = "settings"
	KindOTAState    Kind = "ota/state"
	KindConfigState Kind = "config/state"
)

// Subscriptions are the topic filters the server needs.
var Subscriptions = []string{
	"mcold/+/rec", "mcold/+/status", "mcold/+/online",
	"mcold/+/settings", "mcold/+/ota/state", "mcold/+/config/state",
}

// ParseTopic extracts the serial number and kind from mcold/<sn>/<kind>.
// Server->device topics (mcold/v1/...) and anything unknown return ok=false.
func ParseTopic(topic string) (sn string, kind Kind, ok bool) {
	parts := strings.Split(topic, "/")
	if len(parts) < 3 || parts[0] != "mcold" || parts[1] == "" || parts[1] == "v1" {
		return "", "", false
	}
	sn = parts[1]
	k := Kind(strings.Join(parts[2:], "/"))
	switch k {
	case KindRec, KindStatus, KindOnline, KindSettings, KindOTAState, KindConfigState:
		return sn, k, true
	}
	return "", "", false
}
