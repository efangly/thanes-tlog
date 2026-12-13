package postgres

import (
	"errors"
	"fmt"
	"log/slog"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open connects to Postgres.
func Open(dsn string) (*gorm.DB, error) {
	return gorm.Open(postgres.Open(dsn), &gorm.Config{
		TranslateError: true,
		Logger:         logger.Default.LogMode(logger.Warn),
	})
}

// MigrateOptions controls optional TimescaleDB features.
type MigrateOptions struct {
	Timescale     bool
	RetentionDays int // 0 = keep forever
}

// Migrate creates/updates tables and, when enabled, hypertables and policies.
// All steps are idempotent.
func Migrate(db *gorm.DB, opt MigrateOptions, log *slog.Logger) error {
	if opt.Timescale {
		if err := db.Exec(`CREATE EXTENSION IF NOT EXISTS timescaledb`).Error; err != nil {
			log.Warn("timescaledb extension unavailable, using plain tables", "err", err)
			opt.Timescale = false
		}
	}
	if err := db.AutoMigrate(&deviceModel{}, &tripModel{}, &recordModel{}, &statusLogModel{},
		&configModel{}, &firmwareModel{}, &otaJobModel{}); err != nil {
		return fmt.Errorf("automigrate: %w", err)
	}
	if !opt.Timescale {
		return nil
	}
	for _, t := range []struct{ table, segment string }{
		{"trip_records", "sn"}, {"device_status_log", "sn"},
	} {
		col := "ts"
		stmts := []string{
			fmt.Sprintf(`SELECT create_hypertable('%s','%s', chunk_time_interval => INTERVAL '1 day', if_not_exists => TRUE, migrate_data => TRUE)`, t.table, col),
			fmt.Sprintf(`ALTER TABLE %s SET (timescaledb.compress, timescaledb.compress_segmentby = '%s')`, t.table, t.segment),
			fmt.Sprintf(`SELECT add_compression_policy('%s', INTERVAL '7 days', if_not_exists => TRUE)`, t.table),
		}
		if opt.RetentionDays > 0 {
			stmts = append(stmts, fmt.Sprintf(`SELECT add_retention_policy('%s', INTERVAL '%d days', if_not_exists => TRUE)`, t.table, opt.RetentionDays))
		}
		for _, s := range stmts {
			if err := db.Exec(s).Error; err != nil {
				return fmt.Errorf("timescale %s: %w", t.table, err)
			}
		}
	}
	return nil
}

// mapErr converts gorm errors to domain errors.
func mapErr(err error, notFound, conflict error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return notFound
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return conflict
	}
	return err
}
