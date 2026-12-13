// Package mqttpub publishes server -> device messages on mcold/v1/<sn>/...
package mqttpub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"foam/internal/port"
)

type Publisher struct {
	c mqtt.Client
}

var _ port.Publisher = (*Publisher)(nil)

// New wraps a connected (or auto-reconnecting) paho client.
func New(c mqtt.Client) *Publisher { return &Publisher{c: c} }

func topic(sn, leaf string) string { return fmt.Sprintf("mcold/v1/%s/%s", sn, leaf) }

func (p *Publisher) publish(ctx context.Context, t string, retained bool, payload []byte) error {
	if !p.c.IsConnectionOpen() {
		return errors.New("mqtt not connected")
	}
	tok := p.c.Publish(t, 1, retained, payload)
	done := make(chan struct{})
	go func() { tok.Wait(); close(done) }()
	select {
	case <-done:
		return tok.Error()
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return errors.New("mqtt publish timeout")
	}
}

func (p *Publisher) PublishAck(ctx context.Context, sn, tripID string, upto int) error {
	b, _ := json.Marshal(map[string]any{"trip_id": tripID, "upto": upto})
	return p.publish(ctx, topic(sn, "ack"), false, b)
}

func (p *Publisher) PublishConfig(ctx context.Context, sn string, doc []byte) error {
	return p.publish(ctx, topic(sn, "config"), true, doc)
}

// PublishFirmware sends the file name retained; an empty name clears the retained message.
func (p *Publisher) PublishFirmware(ctx context.Context, sn, filename string) error {
	return p.publish(ctx, topic(sn, "firmware"), true, []byte(filename))
}
