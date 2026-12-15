package mqtt

import (
	"context"
	"errors"
	"hash/fnv"
	"log/slog"
	"net/url"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"foam/internal/domain"
	"foam/internal/port"
)

// Options configure the shared broker connection (used for both subscribe and publish).
type Options struct {
	BrokerURL string
	Username  string
	Password  string
	ClientID  string
	Workers   int // message workers; messages of one sn always go to the same worker (ordered)
}

type job struct {
	topic   string
	payload []byte
}

// Subscriber routes device messages to the Ingest port.
type Subscriber struct {
	log     *slog.Logger
	ingest  port.Ingest
	workers int
	queues  []chan job
	wg      sync.WaitGroup
	cancel  context.CancelFunc
}

func NewSubscriber(log *slog.Logger, workers int) *Subscriber {
	if workers < 1 {
		workers = 4
	}
	return &Subscriber{log: log, workers: workers}
}

// Bind sets the ingest service and starts the workers. Call before connecting.
func (s *Subscriber) Bind(in port.Ingest) {
	s.ingest = in
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.queues = make([]chan job, s.workers)
	for i := range s.queues {
		q := make(chan job, 1024)
		s.queues[i] = q
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			for {
				select {
				case j := <-q:
					s.handle(ctx, j)
				case <-ctx.Done():
					// drain what is queued so nothing already received is lost
					for {
						select {
						case j := <-q:
							s.handle(context.Background(), j)
						default:
							return
						}
					}
				}
			}
		}()
	}
}

// Close stops workers after draining their queues.
func (s *Subscriber) Close() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

// NewClient builds the paho client. Persistent session (CleanSession=false) so
// QoS1 `rec` messages sent while the server was down are delivered on reconnect.
func NewClient(o Options, s *Subscriber, log *slog.Logger) paho.Client {
	opts := paho.NewClientOptions().
		AddBroker(o.BrokerURL).SetClientID(o.ClientID).
		SetUsername(o.Username).SetPassword(o.Password).
		SetCleanSession(false).SetAutoReconnect(true).SetConnectRetry(true).
		SetConnectRetryInterval(5 * time.Second).SetKeepAlive(30 * time.Second).
		SetOrderMatters(false) // handlers only enqueue; ordering is kept per sn by the worker shards
	opts.SetOnConnectHandler(func(c paho.Client) {
		filters := make(map[string]byte, len(Subscriptions))
		for _, f := range Subscriptions {
			filters[f] = 1
		}
		if t := c.SubscribeMultiple(filters, s.onMessage); t.Wait() && t.Error() != nil {
			log.Error("mqtt subscribe failed", "err", t.Error())
			return
		}
		log.Info("mqtt connected and subscribed", "broker", o.BrokerURL)
	})
	opts.SetConnectionLostHandler(func(_ paho.Client, err error) { log.Warn("mqtt connection lost", "err", err) })
	opts.SetConnectionNotificationHandler(connectionNotifier(log, o.BrokerURL))
	return paho.NewClient(opts)
}

// connectionNotifier logs every failed connection attempt: TLS verification
// errors, refused credentials and an unreachable broker. paho retries silently
// (ConnectRetry/AutoReconnect), so without this the only sign is /readyz
// failing. While the broker stays down, attempts come every few seconds, so
// only the first few and then every 12th (about once a minute) are logged.
func connectionNotifier(log *slog.Logger, brokerURL string) paho.ConnectionNotificationHandler {
	broker := brokerURL
	if u, err := url.Parse(brokerURL); err == nil {
		broker = u.Redacted() // never write a password from the URL to the log
	}
	var failures atomic.Int64
	return func(_ paho.Client, n paho.ConnectionNotification) {
		switch n := n.(type) {
		case paho.ConnectionNotificationConnected:
			failures.Store(0)
		case paho.ConnectionNotificationFailed:
			c := failures.Add(1)
			if c <= 3 || c%12 == 0 {
				log.Error("mqtt connect failed", "broker", broker, "consecutive_failures", c, "err", n.Reason)
			}
		}
	}
}

func (s *Subscriber) onMessage(_ paho.Client, m paho.Message) {
	sn, _, ok := ParseTopic(m.Topic())
	if !ok {
		return
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(sn))
	payload := append([]byte(nil), m.Payload()...)
	s.queues[int(h.Sum32())%len(s.queues)] <- job{topic: m.Topic(), payload: payload}
}

func (s *Subscriber) handle(ctx context.Context, j job) {
	// One bad message must not take the whole server down.
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("panic while handling message", "topic", j.topic, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	sn, kind, ok := ParseTopic(j.topic)
	if !ok {
		return
	}
	err := s.dispatch(ctx, sn, kind, j.payload)
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrUnregistered):
		s.log.Warn("dropping message from unregistered device", "sn", sn, "kind", kind)
	default:
		s.log.Error("handle message failed", "sn", sn, "kind", kind, "err", err)
	}
}

func (s *Subscriber) dispatch(ctx context.Context, sn string, kind Kind, p []byte) error {
	// An empty payload on a retained topic is a clear, not data.
	if len(p) == 0 {
		return nil
	}
	switch kind {
	case KindRec:
		c, err := ParseRec(sn, p)
		if err != nil {
			return err
		}
		return s.ingest.Rec(ctx, c)
	case KindStatus:
		st, err := ParseStatus(p)
		if err != nil {
			return err
		}
		return s.ingest.Status(ctx, sn, st)
	case KindOnline:
		on, err := ParseOnline(p)
		if err != nil {
			return err
		}
		return s.ingest.Online(ctx, sn, on)
	case KindSettings:
		raw, rev, err := ParseSettings(p)
		if err != nil {
			return err
		}
		return s.ingest.Settings(ctx, sn, raw, rev)
	case KindConfigState:
		st, err := ParseConfigState(p)
		if err != nil {
			return err
		}
		return s.ingest.ConfigState(ctx, sn, st)
	case KindOTAState:
		st, err := ParseOTAState(p)
		if err != nil {
			return err
		}
		return s.ingest.OTAState(ctx, sn, st)
	}
	return nil
}
