// Package config loads settings from the environment (.env is read if present).
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	DatabaseURL   string
	Timescale     bool
	RetentionDays int

	MQTTBrokerURL string
	MQTTUsername  string
	MQTTPassword  string
	MQTTClientID  string
	MQTTWorkers   int

	HTTPAddr string
	BasePath string // "" or "/prefix"

	JWTSecret    string
	JWTIssuer    string
	JWTAudience  string
	ClaimSubject string
	ClaimTenant  string
	ClaimDept    string
	ClaimRole    string
	AdminRoles   []string
	SecretKeyB64 string

	// Firmware file storage; all four or none.
	S3Endpoint  string
	S3AccessKey string
	S3SecretKey string
	S3Bucket    string
}

func Load() (*Config, error) {
	_ = godotenv.Load()
	host, _ := os.Hostname()
	c := &Config{
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		Timescale:     boolEnv("TIMESCALE", true),
		MQTTBrokerURL: os.Getenv("MQTT_BROKER_URL"),
		MQTTUsername:  os.Getenv("MQTT_USERNAME"),
		MQTTPassword:  os.Getenv("MQTT_PASSWORD"),
		MQTTClientID:  env("MQTT_CLIENT_ID", "mcold-server-"+host),
		HTTPAddr:      env("HTTP_ADDR", ":8080"),
		BasePath:      basePath(os.Getenv("BASE_PATH")),
		JWTSecret:     os.Getenv("JWT_SECRET"),
		JWTIssuer:     os.Getenv("JWT_ISSUER"),
		JWTAudience:   os.Getenv("JWT_AUDIENCE"),
		ClaimSubject:  env("JWT_CLAIM_SUBJECT", "id"),
		ClaimTenant:   env("JWT_CLAIM_TENANT", "tenantId"),
		ClaimDept:     env("JWT_CLAIM_DEPARTMENTS", "departmentIds"),
		ClaimRole:     env("JWT_CLAIM_ROLE", "role"),
		AdminRoles:    strings.Split(env("JWT_ADMIN_ROLES", "SUPER,ADMIN"), ","),
		SecretKeyB64:  os.Getenv("SECRET_KEY"),
		S3Endpoint:    os.Getenv("S3_ENDPOINT"),
		S3AccessKey:   os.Getenv("S3_ACCESS_KEY"),
		S3SecretKey:   os.Getenv("S3_SECRET_KEY"),
		S3Bucket:      os.Getenv("S3_BUCKET"),
	}
	var err error
	if c.RetentionDays, err = intEnv("RETENTION_DAYS", 0); err != nil {
		return nil, err
	}
	if c.MQTTWorkers, err = intEnv("MQTT_WORKERS", 4); err != nil {
		return nil, err
	}
	var missing []string
	for k, v := range map[string]string{"DATABASE_URL": c.DatabaseURL, "MQTT_BROKER_URL": c.MQTTBrokerURL,
		"JWT_SECRET": c.JWTSecret} {
		if v == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required env: %v", missing)
	}
	set := 0
	for _, v := range []string{c.S3Endpoint, c.S3AccessKey, c.S3SecretKey, c.S3Bucket} {
		if v != "" {
			set++
		}
	}
	if set != 0 && set != 4 {
		return nil, errors.New("set all of S3_ENDPOINT, S3_ACCESS_KEY, S3_SECRET_KEY, S3_BUCKET, or none")
	}
	return c, nil
}

// basePath normalises "tlog", "/tlog/" -> "/tlog"; "" and "/" -> "".
func basePath(v string) string {
	if v = strings.Trim(v, "/ "); v == "" {
		return ""
	}
	return "/" + v
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func boolEnv(k string, def bool) bool {
	if v := os.Getenv(k); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return def
}

func intEnv(k string, def int) (int, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, errors.New(k + " must be a non-negative integer")
	}
	return n, nil
}
