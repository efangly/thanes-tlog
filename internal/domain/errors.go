package domain

import "errors"

var (
	ErrNotFound     = errors.New("not found")
	ErrInvalid      = errors.New("invalid input")
	ErrConflict     = errors.New("conflict")
	ErrForbidden    = errors.New("forbidden")
	ErrUnauthorized = errors.New("unauthorized")
	// ErrUnregistered means MQTT traffic came from a serial number no admin has registered.
	ErrUnregistered = errors.New("device not registered")
	ErrPublish      = errors.New("mqtt publish failed")
	ErrStorage      = errors.New("file storage failed")
	// ErrNoStorage means the server was started without S3 settings.
	ErrNoStorage = errors.New("file storage is not configured")
)
