package postgres

import (
	"context"
	"errors"
	"testing"

	"foam/internal/domain"
)

// A malformed id must be answered before the database, which would fail it with a 500.
func TestGetTripRejectsNonUUID(t *testing.T) {
	_, err := (&TripRepo{}).GetTrip(context.Background(), "abc")
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
