.PHONY: build test vet run itest up
build: ; go build -o bin/server ./cmd/server
vet:   ; go vet ./...
test:  ; go test ./...
run:   ; go run ./cmd/server
up:    ; docker compose up --build
# needs a reachable Postgres, e.g. `docker compose up -d db`
itest: ; TEST_DATABASE_URL="postgres://foam:foam@localhost:5432/foam?sslmode=disable" TEST_TIMESCALE=1 go test -count=1 ./internal/adapter/out/postgres
