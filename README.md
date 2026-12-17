# foam — mCOLD backend

Go + Fiber v3 + GORM (Postgres/TimescaleDB), hexagonal. Spec source: mCOLD `docs/server` (mqtt-topics v1.3, server-mqtt-brief v0.15).

Client-facing documentation (API, data models, SSE, multi-product guide) lives in the shared wiki: `../docs/mcold/` (start at `../docs/README.md`).

## Layout
```
cmd/server            wiring only
internal/domain       pure types/rules (no gorm/fiber/paho)
internal/port         in.go (driving) / out.go (driven) interfaces
internal/app          use cases: ingest, device, config, trip, firmware
internal/adapter/in   mqtt (subscriber, parsers), http (Fiber REST + SSE)
internal/adapter/out  postgres, mqttpub, s3store (firmware files), auth (JWT), eventbus, crypto
internal/testutil     in-memory fakes of the out ports
```
Dependencies point inward: adapter -> port <- app -> domain.

## MQTT
Subscribed (QoS1, persistent session): `mcold/+/{rec,status,online,settings,ota/state,config/state}`.
Published: `mcold/v1/<sn>/ack` (QoS1), `config` (QoS1, retained), `firmware` (QoS1, retained; empty payload clears).

- `rec`: rows stored idempotently by `(trip_id, seq)`. **ACK is sent only after the DB commit** and never past a gap (`upto` = highest contiguous seq). Duplicates are re-ACKed. If the device clock was unknown (`timeok=false`) the row's `ts` falls back to the trip's creation time and `timestamp` is returned as `null`.
- `status`: updates `devices.last_status`/`last_seen_at` (liveness) and is appended to `device_status_log`.
- The broker keeps one `config` document per device, so a push made while the newest `rev` is still `pending` carries that rev's changes into the new one (the newer value wins) and marks the old rev `superseded`.
- `config/state` closes the matching `rev`; `ota/state=ok` clears the retained `firmware` topic.
- **Devices must be registered first** (REST). Messages from unknown serial numbers are dropped and logged; their `rec` is not ACKed, so the device keeps the data and retries with backoff (up to 4 h).

Broker requirements: max message size >= 8 KB; for production TLS 8883, per-device login and ACL (device publishes `mcold/<sn>/#`, subscribes `mcold/v1/<sn>/#`; only the server may publish `mcold/v1/#`). Wi-Fi passwords travel in `config` in clear, so TLS is required before using Wi-Fi slots in production.

## REST (`/api/v1`, `Authorization: Bearer <JWT>`)
With `BASE_PATH=/tlog` every route, health checks included, is served under `/tlog`.

Any origin may call the API (CORS `*`); authentication is by bearer token only, not cookies.

Token (HS256/384/512) is verified with the shared `JWT_SECRET`; `exp` is required, `JWT_ISSUER`/`JWT_AUDIENCE` are checked when set; claims `tenantId`, `departmentIds` (array), `role`, `id` (names configurable via `JWT_CLAIM_*`). Roles in `JWT_ADMIN_ROLES` (default `SUPER,ADMIN`) see their whole tenant and may write; other roles see only their `departmentIds` (read-only). Out-of-scope resources return 404.

| | |
|---|---|
| `POST/GET /devices`, `GET/PATCH/DELETE /devices/:sn` | register (admin; tenant taken from the token). Delete is soft: history is kept, and only the same tenant can register that `sn` again (others get 409) |
| `GET /devices/:sn/config` | last reported settings incl. `editable` / `trip_locked` |
| `POST /devices/:sn/config` | `{"config":{...},"wifi":{"add":[...],"del":[...]},"ota_base":"..."}` -> 202, next `rev`, published retained |
| `GET /devices/:sn/config/history` | revs and their state (passwords never returned) |
| `GET /devices/:sn/trips`, `GET /trips/:id`, `GET /trips/:id/records` | |
| `GET /devices/:sn/records?from&to&type&limit&offset` | RFC3339 times |
| `GET /devices/:sn/events?type=ALARM_HIGH,...` | defaults to alarm/fault events |
| `POST /firmwares/upload` | SUPER: multipart `file` (signed `.bin`), `version`, optional `sn` (hotfix). Stored in the S3 bucket without overwriting, sha256 computed, then registered |
| `DELETE /firmwares/:id` | SUPER: removes the entry and the file; 409 while a device's OTA of it is unfinished |
| `POST/GET /firmwares` | `POST` (SUPER) registers a file already on the file host; entries carry the download `url` |
| `POST/GET /devices/:sn/ota` | admin starts; the job's state |
| `GET /devices/:sn/firmware/latest` | **public, no token**: what this box should run. Its hotfix if it has one (even if a general release is newer), else the newest general upload. 404 for an unknown `sn` or no firmware |
| `DELETE /devices/:sn/firmware/hotfix` | admin: retire the box's hotfixes, back to general releases. A hotfix is uploaded or registered with `sn` |
| `GET /stream?sn=&kind=` | SSE: `status`, `online`, `alarm`, `config`, `ota` (tenant/department filtered) |
| `GET /healthz`, `/readyz` | |

Config pushes are rejected for keys not in `editable`, for `trip_locked` keys while a trip is running, and when the device has not reported settings yet.

## Run / test
```
cp .env.example .env     # fill JWT_SECRET (same secret as the auth server); optional SECRET_KEY for Wi-Fi password encryption
docker compose up --build
make test                # unit tests (no DB needed)
make itest               # Postgres/Timescale integration tests (needs `docker compose up -d db`)
```
