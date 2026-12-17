// Command server wires adapters to the application core and runs the backend.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gorm.io/gorm"

	httpin "foam/internal/adapter/in/http"
	mqttin "foam/internal/adapter/in/mqtt"
	"foam/internal/adapter/out/auth"
	"foam/internal/adapter/out/crypto"
	"foam/internal/adapter/out/eventbus"
	"foam/internal/adapter/out/mqttpub"
	"foam/internal/adapter/out/postgres"
	"foam/internal/adapter/out/s3store"
	configsvc "foam/internal/app/config"
	devicesvc "foam/internal/app/device"
	firmwaresvc "foam/internal/app/firmware"
	"foam/internal/app/ingest"
	tripsvc "foam/internal/app/trip"
	"foam/internal/platform/config"
	"foam/internal/port"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// ---- outbound adapters ----
	db, err := postgres.Open(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if err := postgres.Migrate(db, postgres.MigrateOptions{Timescale: cfg.Timescale, RetentionDays: cfg.RetentionDays}, log); err != nil {
		return err
	}
	deviceRepo := postgres.NewDeviceRepo(db)
	tripRepo := postgres.NewTripRepo(db)
	statusRepo := postgres.NewStatusRepo(db)
	configRepo := postgres.NewConfigRepo(db)
	firmwareRepo := postgres.NewFirmwareRepo(db)

	var box *crypto.Box
	if cfg.SecretKeyB64 != "" {
		box, err = crypto.New(cfg.SecretKeyB64)
	} else {
		log.Warn("SECRET_KEY not set: deriving the Wi-Fi password key from JWT_SECRET (changing JWT_SECRET will make stored Wi-Fi passwords unreadable)")
		box, err = crypto.NewDerived(cfg.JWTSecret)
	}
	if err != nil {
		return err
	}
	verifier, err := auth.NewHMAC(cfg.JWTSecret, cfg.JWTIssuer, cfg.JWTAudience,
		auth.Claims{Subject: cfg.ClaimSubject, Tenant: cfg.ClaimTenant, Departments: cfg.ClaimDept,
			Role: cfg.ClaimRole, AdminRoles: cfg.AdminRoles})
	if err != nil {
		return err
	}
	bus := eventbus.New()

	var files port.FileStore // stays a nil interface without S3 settings
	if cfg.S3Endpoint != "" {
		s3, err := s3store.New(cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket)
		if err != nil {
			return fmt.Errorf("file storage: %w", err)
		}
		files = s3
	} else {
		log.Warn("S3_* not set: firmware upload and delete are disabled")
	}

	// MQTT: the subscriber and publisher share one client. The subscriber is
	// bound to the ingest service after it is built (ingest needs the publisher).
	sub := mqttin.NewSubscriber(log, cfg.MQTTWorkers)
	client := mqttin.NewClient(mqttin.Options{BrokerURL: cfg.MQTTBrokerURL, Username: cfg.MQTTUsername,
		Password: cfg.MQTTPassword, ClientID: cfg.MQTTClientID}, sub, log)
	pub := mqttpub.New(client)

	// ---- application services ----
	ingestSvc := ingest.New(deviceRepo, tripRepo, statusRepo, configRepo, firmwareRepo, pub, bus, log)
	sub.Bind(ingestSvc)

	// ---- inbound adapters ----
	srv := httpin.New(httpin.Deps{
		BasePath: cfg.BasePath,
		Devices:  devicesvc.New(deviceRepo),
		Configs:  configsvc.New(deviceRepo, configRepo, pub, box),
		Trips:    tripsvc.New(deviceRepo, tripRepo),
		Firmware: firmwaresvc.New(deviceRepo, firmwareRepo, pub, files),
		Bus:      bus,
		Verifier: verifier,
		Ready:    func() error { return ready(db, client.IsConnectionOpen()) },
		Log:      log,
	})

	client.Connect() // non-blocking: ConnectRetry keeps trying in the background

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Listen(cfg.HTTPAddr) }()
	log.Info("started", "http", cfg.HTTPAddr)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	_ = srv.Shutdown()
	client.Disconnect(500)
	sub.Close() // drain queued messages into the DB
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
	return nil
}

func ready(db *gorm.DB, mqttUp bool) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if !mqttUp {
		return errors.New("mqtt disconnected")
	}
	return nil
}
