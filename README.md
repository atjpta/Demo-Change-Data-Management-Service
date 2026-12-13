# CDMS — Change Data Management Service

This is prototype for ***Change Data Management Service***
- emulating a real inventory service (with limited features).
- developing a change data service with different update mechanisms.
- implementing exactly once change with possible failure handles.
- performing tests under spike loads.

### Contents

1. [Feature status](#1-feature-status)
2. [Tech stack & lib](#2-tech-stack--lib)
3. [Setup and running](#3-setup-and-running)
4. [Architecture](#4-architecture)
5. [Processing flows](#5-processing-flows)
6. [Database](#6-database)
7. [Exactly-once mechanism](#7-exactly-once-mechanism)
8. [Scenarios and handling](#8-scenarios-and-handling)
9. [Testing guide](#9-testing-guide)
10. [Measured results](#10-measured-results)
11. [What I learned](#11-what-i-learned)
12. [Limitations and next steps](#12-limitations-and-next-steps)
13. [Command reference](#13-command-reference)

## 1. Feature status

- [x] Receive product changes from 3 sources: webhook, Excel upload, scheduled fetch (cron job) from Vietful
- [x] Exactly-once processing: detects `stale`, `duplicate`, `unchanged`; per-product lock for concurrent writes
- [x] Change log for every record, including rejected ones (`cdms_change_logs`)
- [x] Failure handling: 200 only after commit, DB retries, upload jobs resume after a crash, fetch checkpoint
- [x] Upload job status API (`GET /api/v1/products/uploads/:jobId`) and `/health`
- [x] Generic core (`pkg/cdms`) that other resources can reuse
- [x] Docker / Docker Compose deployment
- [x] Simulators (webhook, upload, mock Vietful API) and spike-load tests with measured results
- [ ] Delete events (`product.deleted`): currently rejected as `invalid`
- [ ] Resources other than products (orders, inventory…): the core supports them, only `product` is built
- [ ] Webhook authentication (signature / shared secret)
- [ ] Read API for products and change logs (data is only queryable in the database)
- [ ] Retry API for `failed` upload jobs
- [ ] Automated tests (`go test`): testing is done manually with the simulators
- [ ] Real Vietful API: only tested against the mock
- [ ] Running several CDMS instances at once (see [Limitations](#12-limitations-and-next-steps))

## 2. Tech stack & lib
- Go 1.26, Gin, GORM, Air
- PostgreSQL 17
- Docker, Docker Compose
- xuri/excelize (read uploaded `.xlsx`)
- go-playground/validator (validate payload)
- google/uuid (UUID v7)
- caarlos0/env, joho/godotenv (config)
- brianvoe/gofakeit (fake data for seed / load test)

## 3. Setup and running

**Docker** (Postgres + API, auto-migrate on start)
```powershell
Copy-Item .env.example .env
docker compose up --build -d
go run ./cmd/seed -products 100 # (optional, run on host) seed fake products
```

**Local** (needs Go 1.26+ and a running PostgreSQL)
```powershell
Copy-Item .env.example .env     # set DB_USER / DB_PASSWORD / DB_NAME
go run ./cmd/migrate            # create tables
go run ./cmd/seed -products 100 # (optional) seed fake products
go run ./cmd/simulator vietful  # (optional, separate terminal) mock Vietful for the fetch job
go tool air                     # or: go run ./cmd/server
```

Check: `curl.exe http://localhost:8080/health` → `{"database":"up","status":"ok"}`

## 4. Architecture

Product data comes from **3 sources**, and all of them go through **one** processor before being saved:

```
Webhook   Vietful pushes a change     →  POST /api/v1/products/webhooks  ┐
Upload    User uploads an .xlsx file  →  background job reads the rows   ├→  pkg/cdms Processor  →  PostgreSQL
Fetch     Cron job asks Vietful API   →  "what changed since last time?" ┘
```

- **Webhook**: replies 200 only after the data is saved.
- **Upload**: progress is stored in `upload_jobs`, so a job continues after a restart.
- **Fetch** (cron job): runs every `FETCH_INTERVAL`; the last position is stored in `cdms_checkpoints`.

**Inside the Processor** (one DB transaction per batch, retried up to 3 times):

1. **Validate**: bad rows → `invalid`
2. **Dedupe**: same key twice in one batch → keep the newest, others → `duplicate`
3. **Lock** each product key (Postgres advisory lock)
4. **Compare** with the stored row: older → `stale`, same content → `unchanged`
5. **Write** new data → `created` / `updated`
6. **Log** every result to `cdms_change_logs`

### Project layout

```
cmd/
  server/      HTTP server + fetch cron job + upload workers
  migrate/     create tables
  seed/        fake data
  simulator/   webhook / upload / mock Vietful test tools
internal/
  config/      env config
  database/    Postgres connection, migrations
  delivery/    HTTP router + handlers, fetch cron job
  services/    product CDMS, upload, fetch, Vietful client
  models/      GORM models (Product, UploadJob)
  types/       request / data structs
  validation/  payload validation
  factory/     fake products
pkg/cdms/      generic CDMS core (Resource[T], Processor, change log, checkpoint)
```

## 5. Processing flows

###  CDMS core (`pkg/cdms`)

Each source turns its data into `Record`s and calls `Process(ctx, records)`.

**1. Before saving** (in memory)
- Normalize (trim, uppercase size, …) and validate → bad rows: `invalid`
- Same product twice in one batch → keep the newest, the rest: `duplicate`
- Hash the data (`sha256`) to detect "same content" later

**2. Saving** (one transaction)
- Lock each product key (advisory lock, sorted → no deadlocks)
- Compare with the stored row:
  - not found → `created`
  - older `ChangedAt` → `stale` (ignored)
  - same hash → `unchanged` (content not rewritten)
  - newer, different content → `updated`
- Every record, rejected ones included, gets a row in `cdms_change_logs`
- DB error → retry up to 3 times; still failing → batch rolled back, records `failed`

**`ChangedAt` by source:** webhook = event `occurredAt` · upload = time the file was received · fetch = Vietful `updatedAt`

###  Webhook

```
request → decode (≤1MB) → validate event → Process (1 record)
  → committed  → 200 {status}
  → invalid    → 422
  → DB error   → 500  (Vietful resends; the retry becomes unchanged/stale/updated depending on the data)
```

200 is returned **only after the commit**, so success is never reported for data that was not stored.

###  Excel upload

**1. Request:** save the file to `UPLOAD_DIR` → create an `upload_jobs` row (`queued`) → reply `202 {jobId}` right away.

**2. Background job:**
- Read rows one by one (the whole file is never loaded into memory)
- Every 500 rows → `Process` → save `last_committed_row`
- Done → `done`, file deleted · Error → `failed`, file kept for inspection

**3. After a crash:** on start, the server resumes `queued` / `processing` jobs from `last_committed_row`.

Bad rows (missing columns, invalid `isActive`, `productId` repeated in the file) are logged as `invalid`; they do not fail the whole file.

### Scheduled fetch (cron job)

Runs every `FETCH_INTERVAL`:
- Load the checkpoint (first run: empty → fetch everything)
- Fetch products changed since the checkpoint, page by page → `Process` each page
- All pages OK → move the checkpoint to the newest `updatedAt`
- Any error → stop, checkpoint not moved → the next run retries from the same point

Pages use a cursor `(updatedAt, productId)` instead of page numbers, so data changing mid-fetch never makes a product be skipped. The OAuth2 token is cached and refreshed on `401`.

---

## 6. Database

- `products`: current product data (`product_id` unique; `source_changed_at` + `content_hash` used to compare)
- `cdms_change_logs`: one row for every record processed, with its result
- `cdms_checkpoints`: where the fetch cron job stopped last time
- `upload_jobs`: upload jobs and their progress

![Database schema](docs/database.png)

There are no foreign keys: tables are linked logically only (`cdms_change_logs.resource_key` → `products.product_id`), because change logs must also keep invalid records whose product does not exist.

Useful queries:

```sql
-- History of one product
SELECT created_at, source, action, errors FROM cdms_change_logs
WHERE resource = 'product' AND resource_key = 'P001' ORDER BY created_at;

-- Counts per source and action
SELECT source, action, count(*) FROM cdms_change_logs GROUP BY 1, 2 ORDER BY 1, 2;

-- Unfinished or failed uploads
SELECT id, filename, status, last_committed_row, error FROM upload_jobs WHERE status <> 'done';
```

---

## 7. Exactly-once mechanism

Sources may send the same data more than once (**at-least-once**); CDMS makes processing **idempotent**, so the result is the same as receiving it exactly once:

- **Older data** (`ChangedAt` < stored) → `stale`, ignored
- **Same content** (same `content_hash`) → `unchanged`, nothing rewritten
- **Two writers at once** → advisory lock per key, taken in sorted order (no deadlocks), works even for keys not inserted yet
- **Success only after commit**: reply 200, save upload progress, move the checkpoint only once the data is saved
- **Safety net**: `product_id` UNIQUE in the database

---

## 8. Scenarios and handling

Example: the database holds `P001`, `ChangedAt = 10:00`, content `H1`.

### Data

| Scenario | Result |
|---|---|
| New product | `created` |
| Same event resent / same file uploaded again | `unchanged` (nothing written) |
| Older event arrives late (`09:00`) | `stale` (ignored) |
| Newer event, different content (`11:00`, `H2`) | `updated` |
| Newer event, same content (`11:00`, `H1`) | `unchanged`, but the mark moves to `11:00` |
| Only whitespace / letter case differs | `unchanged` (data normalized before hashing) |
| Missing field, too long, `occurredAt` > 5 min in the future, `product.deleted` | `invalid`, 422 |
| Bad JSON / body > 1MB / not `.xlsx` / file too large | 400 / 413 |
| Same `productId` twice in one batch / one Excel file | newest kept → `duplicate` / later rows `invalid` |
| Excel file missing columns or unreadable | job `failed`, file kept |

### Concurrency

- **Many updates to the same product at once** (any source) → advisory lock, one at a time, newest `ChangedAt` wins.
- **Two requests create the same product** → the lock also covers keys not inserted yet → no unique violation.
- **Overlapping batches** → locks taken in sorted order → no deadlock.
- **A fetch runs longer than `FETCH_INTERVAL`** → runs are sequential; the next starts after the previous ends.

### Failures

| Failure | Recovery |
|---|---|
| CDMS crashes before commit | rolled back, no 200 → Vietful resends |
| CDMS crashes after commit, before 200 | Vietful resends → `unchanged` |
| CDMS crashes during upload | job resumes from `last_committed_row` on restart |
| CDMS crashes during fetch / Vietful API down | checkpoint not moved → next run retries |
| Vietful token expired (401) | new token, retry once |
| Vietful loses a webhook | the fetch cron job picks the change up later |
| Database error | retry 3 times; still failing → `failed`, webhook 500, `/health` 503 |
| Host / container restart | no state in memory: everything is in Postgres + upload volume |
| Client cancels the request | context canceled → rolled back |

---

## 9. Testing guide

A full demo, each step gives the command and the result you should see.

> Commands are for **Windows PowerShell**. Use `curl.exe` (plain `curl` in PowerShell is `Invoke-WebRequest`).
> **SQL checks** can be run in any client (psql, DBeaver, pgAdmin…) connected to the demo database.

### Step 0. Prepare

Requirements: Go 1.26+, PostgreSQL (local, or `docker compose up -d postgres`).

**1. Create the demo database and the config file**

```powershell
psql -U postgres -c "CREATE DATABASE cdms_demo"
# or with Docker: docker compose exec postgres createdb -U postgres cdms_demo
Copy-Item .env.example .env
```

**2. Edit `.env`**: set your DB user/password and (the fetch job stays off until step 6):

```
DB_NAME=cdms_demo
FETCH_INTERVAL=0
```

**3. Create the tables and start the server** (**terminal 1**, keep it open to watch the log):

```powershell
go run ./cmd/migrate -fresh
go run ./cmd/server
```

**4. Check** (in another terminal) → `{"database":"up","status":"ok"}`

```powershell
curl.exe http://localhost:8080/health
```

### Step 1. Webhook: exactly-once

Send the events in [testdata/webhook/](testdata/webhook/) **in this order**, all for product `DEMO-001`:

| # | File | Event | Expected response |
|---|---|---|---|
| 1 | `01_new_product.json` | 10:00, "Shirt A" | `200` `"status":"created"` |
| 2 | `01_new_product.json` (again) | same event resent | `200` `"status":"unchanged"` |
| 3 | `02_older_event.json` | 09:00, older | `200` `"status":"stale"` |
| 4 | `03_newer_event.json` | 11:00, "Shirt B" | `200` `"status":"updated"` |
| 5 | `04_newer_same_content.json` | 12:00, same content | `200` `"status":"unchanged"` |
| 6 | `05_late_event.json` | 11:30, arrives late | `200` `"status":"stale"` |
| 7 | `06_invalid_missing_sku.json` | no `sku` | `422` `validation failed` |
| 8 | `07_unsupported_delete.json` | `product.deleted` | `422` `validation failed` |
| 9 | `08_malformed.json` | broken JSON | `400` `invalid JSON` |

Send one event (change the file name for each step), or send all 9 in order with the loop:

```powershell
# one event
curl.exe -s -H "Content-Type: application/json" -d "@testdata/webhook/01_new_product.json" http://localhost:8080/api/v1/products/webhooks
```

Check in SQL:

```sql
SELECT product_name, source_changed_at FROM products WHERE product_id = 'DEMO-001';
-- Shirt B, 12:00 UTC  (event 5 moved the mark to 12:00, so event 6 at 11:30 is stale)
SELECT source_ref, action, errors FROM cdms_change_logs WHERE source = 'webhook' ORDER BY created_at;
-- one row per event: created, unchanged, stale, updated, unchanged, stale, invalid, invalid
```

### Step 2. Concurrency: 50 events for one product at the same time

```powershell
Add-Type -AssemblyName System.Net.Http
$client = New-Object System.Net.Http.HttpClient
$tasks = foreach ($i in 1..50) {
  $body = '{"eventId":"race-' + $i + '","event":"product.updated","occurredAt":"2026-12-01T10:00:' + $i.ToString('00') + 'Z","data":{"productId":"RACE-001","sku":"SKU-RACE-001","productName":"Race ' + $i + '","isActive":true}}'
  $content = New-Object System.Net.Http.StringContent($body, [System.Text.Encoding]::UTF8, 'application/json')
  $client.PostAsync('http://localhost:8080/api/v1/products/webhooks', $content)
}
[System.Threading.Tasks.Task]::WaitAll([System.Threading.Tasks.Task[]]$tasks)
$tasks | ForEach-Object { [int]$_.Result.StatusCode } | Group-Object | Select-Object @{n='HTTP';e={$_.Name}}, Count
# HTTP 200, Count 50
```

```sql
SELECT product_name FROM products WHERE product_id = 'RACE-001';   -- Race 50 (the newest event wins)
SELECT action, count(*) FROM cdms_change_logs WHERE resource_key = 'RACE-001' GROUP BY 1;
-- created 1, the rest updated / stale (49 in total), no errors in the server log
```

### Step 3. Webhook spike

```powershell
go run ./cmd/simulator webhook -n 5000 -c 100 -invalid 0.1
```

Expected report: only `200 OK` (~4 500) and `422 Unprocessable Entity` (~500), **no `500`**.

```
=== webhook: 5000 requests in 13.176s (379 req/s)
  200 OK                       4529
  422 Unprocessable Entity     471
```

### Step 4. Excel upload

Upload the files in [testdata/excel/](testdata/excel/) **in order** (02 and 03 depend on 01). Expected results:

| File | Expected job result |
|---|---|
| `01_valid_10_products.xlsx` | `done`, `created=10` |
| `02_update_3_of_10.xlsx` | `done`, `updated=3`, `unchanged=7` |
| `03_same_data_messy_format.xlsx` | `done`, `updated=3`, `unchanged=7` (names go back to 01; extra spaces / lowercase alone change nothing) |
| `04_invalid_rows.xlsx` | `done`, `created=3`, `invalid=8` |
| `05_header_variants.xlsx` | `done`, `created=3` |
| `06_missing_sku_column.xlsx` | `failed`, error `missing required columns [sku]` |
| `07_empty_file.xlsx` | `failed`, error `file is empty` |
| `08_header_only.xlsx` | `done`, no rows |
| `09_blank_rows.xlsx` | `done`, `created=3` |
| `10_large_60000_rows.xlsx` | `done`, `created=58800`, `invalid=1200` |
| `11_wrong_type.csv` | `400` `only .xlsx files are accepted` (no job) |


Upload one file and read its job result with the returned `jobId`, or upload all files in order with the loop (it waits for each job to finish):

```powershell
# one file
curl.exe -s -F "file=@testdata/excel/01_valid_10_products.xlsx" http://localhost:8080/api/v1/products/uploads
# {"jobId":"<jobId>","status":"queued"}
curl.exe -s http://localhost:8080/api/v1/products/uploads/<jobId>
```

### Step 5. Crash during an upload → resume

1. Upload a big file (100 000 rows, ~12 MB):
   ```powershell
   go run ./cmd/simulator upload -rows 100000 -invalid 0
   ```
2. As soon as terminal 1 shows `committed up to row ...`, **stop the server with Ctrl+C** (the job takes ~10 s, so be quick; if it already says `done`, run step 1 again).
3. The job is left unfinished:
   ```sql
   SELECT id, status, last_committed_row FROM upload_jobs ORDER BY received_at DESC LIMIT 1;
   -- processing, 11001 (any number below 100001)
   ```
4. Start the server again: `go run ./cmd/server`. The log shows `resuming "..." after row 11001`, then `done`.
5. Check that every row was written exactly once:
   ```sql
   SELECT count(*), count(DISTINCT source_ref) FROM cdms_change_logs WHERE source_ref LIKE '<jobId>#%';
   -- 100000 | 100000
   ```

### Step 6. Scheduled fetch from Vietful (mock)

1. **Terminal 2**: start the mock Vietful API; it changes data every second for 15 seconds:
   ```powershell
   go run ./cmd/simulator vietful -products 500 -tick 1s -new 20 -change 50 -invalid 0 -evolve-for 15s
   ```
2. In `.env` set `FETCH_INTERVAL=5s`, then restart the server in terminal 1 (Ctrl+C, `go run ./cmd/server`).
3. Watch terminal 1:
   ```
   [fetch] no checkpoint, fetching all products
   [fetch] done: 500 items; result: created=500 ...
   [fetch] done: 288 items; result: created=99 updated=173 unchanged=16 ...
   ...
   [fetch] done: 0 items                      ← the mock stopped changing, everything is in sync
   ```
4. Compare the mock with the database; the two numbers must be equal:

```powershell
(curl.exe -s http://localhost:9090/debug/products | ConvertFrom-Json).Count
```

```sql
SELECT count(DISTINCT resource_key) FROM cdms_change_logs
WHERE source = 'fetch' AND action IN ('created', 'updated', 'unchanged');
```

### Step 7. Failures

**Vietful down**
1. Stop the mock in terminal 2 (Ctrl+C).
2. Within 5 s terminal 1 shows `[fetch] failed at page 0: ... (checkpoint not moved)`, and the checkpoint stays the same:
   ```sql
   SELECT source, last_changed_at FROM cdms_checkpoints;
   ```
3. Start the mock again (same command) → the next run logs `[fetch] done: ... items` and catches up.

**Database down**
1. Stop Postgres (`docker compose stop postgres`, or stop the PostgreSQL service).
2. Check health → `503`; send a webhook → `500` `cannot process event, retry later`:

```powershell
curl.exe -s -w " [%{http_code}]\n" http://localhost:8080/health
curl.exe -s -w " [%{http_code}]\n" -H "Content-Type: application/json" -d "@testdata/webhook/03_newer_event.json" http://localhost:8080/api/v1/products/webhooks
```

3. Start Postgres again (`docker compose start postgres`) and run the same 2 commands → health `200`, the webhook is processed normally (`200`), no duplicate rows.

### Reset

`go run ./cmd/migrate -fresh` deletes all demo data so you can start again from step 1.

---

## 10. Measured results

Windows dev machine, local Postgres 18, `APP_ENV=production`:

| Scenario | Result |
|---|---|
| Webhook 5 000 events, 100 concurrent | 280–710 req/s, **0 errors 500**, counts match change logs |
| 50 concurrent events, same product | final value = newest, 0 unique violations |
| Upload 60 000 rows | 3.4 s |
| Server killed at row 45 001, restarted | resumed from 45 001, no duplicate rows |
| Fetch while mock changes data | 1480/1480 products match |

---

## 11. What I learned

**Data correctness**
- "Exactly-once" is not something the network gives you: it comes from **at-least-once delivery + idempotent processing**. Sources may resend; the receiver must make repeats harmless.
- Order changes by the **source's own timestamp** (`ChangedAt`), not by arrival order, because events can arrive late or out of order.
- A **content hash** tells "same data sent again" apart from a real change, so no useless writes happen.
- **Normalize before comparing**: otherwise extra spaces or letter case look like changes.
- Log **every decision** (`created`, `stale`, `invalid`…), not only successful writes: it makes debugging and auditing easy.

**Concurrency**
- **Per-key advisory locks** in Postgres serialize writers on the same product without locking the whole table, and they also work for rows that **do not exist yet** (no race on insert).
- Taking locks **in a fixed order** prevents deadlocks between batches.
- On a transient DB error, **retry the whole transaction** and re-read the state, never decide on old data.

**Failure handling**
- Report success (HTTP 200, saved progress, moved checkpoint) **only after commit**.
- Keep progress **in the database, not in memory** (`last_committed_row`, checkpoint), so a crash only means "continue where it stopped".
- **Cursor pagination** `(updatedAt, id)` instead of page numbers: data changing during a fetch cannot make items be skipped.
- Combine **push (webhook) with pull (scheduled fetch)**: the fetch job fills the gap when a webhook is lost.

**Performance**
- Process in **batches** (500 rows per transaction) and **stream** large files instead of loading them into memory.
- Heavy work goes to a **background job**: the API answers `202` right away.
- **Load tests** show problems you do not see with single requests: tail latency (p99) and DB connection limits.

**Engineering**
- **Go generics** (`Resource[T]`) keep the core independent of the data type, so new resources reuse all the logic above.
- **Simulators and a mock partner API** let you test spikes, crashes and outages without the real system.
- Small, safe containers: **multi-stage Docker build**, distroless image, non-root user.

## 12. Limitations and next steps

- Upload `ChangedAt` = receive time → a file with old data can overwrite newer data. *Fix:* `updatedAt` column in Excel.
- Relies on Vietful keeping the original `occurredAt` when resending. *Fix:* use a version number if available.
- No DB connection limit; p99 latency grows above 50 concurrent requests. *Fix:* `SetMaxOpenConns`, batch webhooks.
- Upload jobs: no parallel limit, unsafe with several instances. *Fix:* worker limit, `FOR UPDATE SKIP LOCKED`.
- Editing `products` by hand makes `content_hash` stale. *Fix:* always write through CDMS.

### Adding a new resource (e.g. orders)

1. Add `source_changed_at` and `content_hash` columns to the model.
2. Implement `cdms.Resource[types.Order]` and create it with `cdms.NewProcessor(db, orderCDMS{})`.
3. Map each source to `cdms.Record`.

Locking, comparison, retries, change logs and checkpoints come from the core.

---

## 13. Command reference

### Run

```powershell
go tool air                    # dev, hot reload (config from .env)
go run ./cmd/server            # run once (no flags, config from .env / env vars)
go build -o bin/server ./cmd/server
```

### `go run ./cmd/migrate`

| Flag | Default | Meaning |
|---|---|---|
| `-v` | `false` | print SQL statements |
| `-fresh` | `false` | drop all tables, then create them again (blocked when `APP_ENV=production`) |

### `go run ./cmd/seed`

| Flag | Default | Meaning |
|---|---|---|
| `-products` | `100` | number of fake products to create |

### `go run ./cmd/simulator webhook`: send webhook events

| Flag | Default | Meaning |
|---|---|---|
| `-url` | `http://localhost:8080` | CDMS base URL |
| `-n` | `100` | number of events |
| `-c` | `10` | concurrent requests |
| `-invalid` | `0.1` | ratio of invalid events (0–1) |
| `-v` | `false` | print the response of each failed event |

### `go run ./cmd/simulator upload`: generate and upload Excel files

| Flag | Default | Meaning |
|---|---|---|
| `-url` | `http://localhost:8080` | CDMS base URL |
| `-rows` | `1000` | product rows per file |
| `-n` | `1` | number of uploads |
| `-c` | `1` | concurrent uploads |
| `-invalid` | `0.05` | ratio of invalid rows (0–1) |
| `-out` | *(temp file)* | keep the Excel file at this path |

### `go run ./cmd/simulator vietful`: mock Vietful API

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `:9090` | listen address |
| `-products` | `200` | initial number of products |
| `-tick` | `15s` | interval between data changes |
| `-new` | `5` | new products per tick |
| `-change` | `10` | changed products per tick |
| `-invalid` | `0.03` | ratio of invalid products (0–1) |
| `-evolve-for` | `0` | stop changing data after this duration (`0` = never) |
| `-client-id` | `demo` | accepted `client_id` |
| `-client-secret` | `demo-secret` | accepted `client_secret` |
| `-token-ttl` | `5m` | access token lifetime |

### Docker

```powershell
docker compose up --build -d                          # start Postgres + API
docker compose logs -f api                            # follow API logs
docker compose run --rm --entrypoint /migrate api     # run migrations in the container
docker compose down                                   # stop, keep data
docker compose down -v                                # stop and delete data
```
