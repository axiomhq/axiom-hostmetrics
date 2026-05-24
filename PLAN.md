# axiom-hostmetrics: Implementation Plan

A terminal UI that scrapes host metrics and ships them to Axiom via OTLP.

> **For the implementer (Claude Code or human):** Work the stages in order. Tick checkboxes as you complete each task. Each stage ends with **🛑 HUMAN CHECKPOINT** — stop, do not proceed past it without the human verifying acceptance criteria. Do not skip ahead or merge stages. If a task is ambiguous, ask before guessing.

---

## Project context

- **Language:** Go (1.22+)
- **Scope:** single-host, interactive-only, metrics only (no logs/traces)
- **Telemetry source:** `hostmetricsreceiver` from `opentelemetry-collector-contrib`, imported as a library — not a separate collector binary
- **Telemetry sink:** `otlphttpexporter` pointed at an Axiom edge endpoint
- **UI:** Bubble Tea + Lipgloss + Bubbles, `ntcharts` for sparklines
- **Binary size:** large (~40–60 MB) is acceptable; prefer consistency with upstream behavior over slimming down

## Target package layout

```
axiom-hostmetrics/
├── cmd/axiom-hostmetrics/main.go
├── internal/
│   ├── config/        # load/save TOML, first-run wizard
│   ├── pipeline/      # receiver → tap → exporter
│   ├── stats/         # counters, ring buffer, latency histogram
│   ├── tui/           # Bubble Tea models, views, keybinds
│   └── logging/       # persistent log file
└── go.mod
```

## Conventions

- All exported types/functions have doc comments.
- No `panic` outside `main`. Errors bubble up; the TUI displays them.
- No secrets in logs, ever. Token is masked as `<first5>••••<last4>` (e.g. `xaat-••••1234`) in any UI or log output — the prefix identifies the token type and is useful to show.
- `gofmt` + `go vet` clean before each checkpoint.
- Tests live next to code (`foo_test.go`), pure-data packages (`stats`, `config`) target meaningful coverage; pipeline/tui packages get smoke tests only.

---

## Stage 0 — Pre-flight

- [x] `go mod init github.com/axiomhq/axiom-hostmetrics`
- [x] Add `.gitignore` (binaries, `*.log`, local config files, `dist/`)
- [x] Add a minimal `README.md` placeholder — full docs come later
- [x] Confirm Go version with `go version` ≥ 1.22
- [x] Pin and add core dependencies, latest stable at time of writing:
  - [x] `github.com/charmbracelet/bubbletea`
  - [x] `github.com/charmbracelet/lipgloss`
  - [x] `github.com/charmbracelet/bubbles`
  - [x] `github.com/NimbleMarkets/ntcharts`
  - [x] `github.com/BurntSushi/toml`
  - [x] `github.com/adrg/xdg`
- [x] **Do not** add collector or OTel deps yet — they come in Stage 3 to keep the dep graph debuggable

### 🛑 HUMAN CHECKPOINT 0

Human verifies:
- `go build ./...` succeeds on an empty `main.go`
- Module path is what they want
- `.gitignore` looks right

---

## Stage 1 — Config & first-run wizard

The wizard is a self-contained Bubble Tea program. Build it standalone first; it gets composed into the main app in Stage 6.

### Config schema (`internal/config/config.go`)

```toml
version = 1
dataset = "my-dataset"
endpoint = "https://us-east-1.aws.edge.axiom.co"
token = "xaat-..."
interval = "10s"   # default scrape interval
```

- [x] Define `Config` struct with TOML tags and a `Version int` field
- [x] `Load() (*Config, error)`: reads from `$XDG_CONFIG_HOME/axiom-hostmetrics/config.toml`; returns a sentinel `ErrNoConfig` if the file is absent (do not auto-create)
- [x] `Save(*Config) error`: writes atomically (write to `.tmp`, `rename`), file mode `0600`, dir mode `0700`
- [x] Env-var overrides applied after load: `AXIOM_TOKEN`, `AXIOM_DATASET`, `AXIOM_ENDPOINT`
- [x] `Validate()` method: token matches `^xaat-.+$`, dataset matches `^[a-zA-Z0-9_-]+$`, endpoint parses as `https://` URL, interval parses via `time.ParseDuration` and is between 1s and 60s
- [x] Tests: round-trip save/load, env override precedence, validation cases (table-driven)

### Wizard (`internal/config/wizard.go`)

A `tea.Model` with three text inputs (dataset, token, endpoint) and a confirm step. Token input uses `EchoMode = EchoPassword`.

- [x] Three `textinput.Model` from `bubbles/textinput`
- [x] Tab / Shift-Tab cycles fields; Enter advances; Esc/`q` cancels with a "config required" exit
- [x] On confirm: run `Validate()`, show inline error if it fails, otherwise return the populated `Config` via a custom `tea.Msg`
- [x] A `Run(initial *Config) (*Config, error)` helper that wraps `tea.NewProgram` for use both standalone and embedded
- [x] Standalone entry point: `cmd/axiom-hostmetrics/main.go` temporarily wired to run the wizard and print the resulting config — this is throwaway, replaced in Stage 6

### 🛑 HUMAN CHECKPOINT 1

Human verifies:
- `go run ./cmd/axiom-hostmetrics` launches the wizard
- Token field is masked
- Invalid input shows an error, valid input writes `config.toml` with mode `0600`
- `cat ~/.config/axiom-hostmetrics/config.toml` shows expected content
- Re-running the binary still launches the wizard (Stage 6 will add the "skip if exists" logic)
- `go test ./internal/config/...` passes

---

## Stage 2 — Stats package

Pure data. No goroutines used by callers — callers own concurrency; the package provides a `sync.Mutex`-protected aggregator. No dependency on Bubble Tea or anything pipeline-related.

- [x] `Aggregator` struct holding:
  - [x] `pointsScraped uint64`, `pointsSent uint64`, `bytesSent uint64`, `exports uint64`, `errors uint64`, `retries uint64`
  - [x] `latencies` — a fixed-size circular buffer of recent export durations (size 1024) for p50/p95
  - [x] `pointsPerSec` — circular buffer of (timestamp, count) for sparkline (size 120 → 2 min at 1Hz tick)
  - [x] `logBuf` — ring buffer of last 200 `LogEntry{Level, Time, Msg}`
  - [x] `state` — enum: `Connecting | Healthy | Retrying | Failed`
  - [x] `lastError string`, `lastExport time.Time`
- [x] Methods: `RecordScrape(points int)`, `RecordExport(points, bytes int, dur time.Duration, err error)` (added `points` to track `pointsSent`), `RecordRetry()`, `Log(level, msg)`, `SetState(state, errMsg)`; also `Tick(now)` for 1Hz rate sampling and `Reset()` for the dashboard `c` keybind
- [x] `Snapshot() Snapshot` — returns an immutable, fully-copied view. The TUI calls this each tick; **no shared slice references** in the returned struct
- [x] `Snapshot` exposes derived values: `P50()`, `P95()`, `PointsPerSecSeries() []float64`
- [x] Tests:
  - [x] Concurrent `RecordExport` from multiple goroutines, snapshot consistency
  - [x] Ring buffer wraparound for both log and points-per-sec
  - [x] Percentile correctness with known inputs

### 🛑 HUMAN CHECKPOINT 2

Human verifies:
- `go test -race ./internal/stats/...` passes
- Coverage on `stats` package is meaningful (eyeball, not a hard number)

---

## Stage 3 — Exporter (against httpbin first)

We wire the OTLP exporter before the receiver so we can drive it with synthetic data and confirm the wire format / auth / headers work in isolation. **No Axiom yet** — point at `https://httpbin.org/anything` or a local `nc`/`mitmproxy` to inspect the POST.

- [x] Add deps:
  - [x] `go.opentelemetry.io/collector/exporter/otlphttpexporter`
  - [x] `go.opentelemetry.io/collector/component`
  - [x] `go.opentelemetry.io/collector/consumer`
  - [x] `go.opentelemetry.io/collector/pdata`
  - [x] (transitive deps will be enormous — that's expected, do not try to prune)
- [x] `internal/pipeline/exporter.go`:
  - [x] `BuildExporter(cfg ExporterConfig, stats *stats.Aggregator) (*Exporter, error)` — wraps `exporter.Metrics` so we can expose `Start/Shutdown` plus a metered `consumer.Metrics`
  - [x] Configure: endpoint, headers (`Authorization: Bearer <token>`, `X-Axiom-Dataset: <dataset>`), `compression: zstd` (confirmed with project owner), retry config kept at defaults; sending queue disabled so `ConsumeMetrics` blocks synchronously
  - [x] Header names confirmed with project owner against current Axiom OTLP docs (2026-05-23)
  - [x] Wrap the produced `exporter.Metrics` in a small struct that records latency + bytes (pre-compression protobuf size) via the stats aggregator
- [x] A throwaway `cmd/exporter-smoketest/main.go` that:
  - [x] Builds the exporter pointed at a local capture server by default (or `--endpoint=<url>` for real targets)
  - [x] Synthesizes a `pmetric.Metrics` with one gauge data point
  - [x] Calls `ConsumeMetrics`, prints captured request + stats snapshot
- [x] Local smoketest run verified:
  - [x] Headers are present and well-formed (`Authorization`, `X-Axiom-Dataset`, `Content-Encoding: zstd`, `Content-Type: application/x-protobuf`)
  - [x] Body is zstd-compressed protobuf (confirmed by zstd magic bytes `28 B5 2F FD`)
  - [x] Token does **not** appear in stdout — `MaskToken` used for any token rendering

### 🛑 HUMAN CHECKPOINT 3

Human verifies:
- Smoketest binary posts a valid OTLP payload to httpbin
- Headers look correct (`Authorization`, `X-Axiom-Dataset` or the documented equivalent)
- Token is masked everywhere it appears in logs
- **Then** human swaps in their real Axiom endpoint and confirms a single test point appears in the Axiom UI for the named dataset
- Delete `cmd/exporter-smoketest/` once verified (or move it under `examples/`)

---

## Stage 4 — Scraper & tap

- [x] Add deps:
  - [x] `github.com/open-telemetry/opentelemetry-collector-contrib/receiver/hostmetricsreceiver`
  - [x] `go.opentelemetry.io/collector/receiver`
  - [x] (resourcedetection processor is optional Stage 7 polish — skip for now)
- [x] `internal/pipeline/tap.go`:
  - [x] Type `Tap` implementing `consumer.Metrics`
  - [x] `ConsumeMetrics(ctx, md pmetric.Metrics)` calls `md.DataPointCount()` → `stats.RecordScrape(n)`, then forwards
- [x] `internal/pipeline/scraper.go`:
  - [x] `BuildScraper(interval time.Duration, downstream consumer.Metrics) (receiver.Metrics, error)` — TelemetrySettings built internally
  - [x] Configures all hostmetrics scrapers: `cpu, load, memory, disk, filesystem, network, paging, processes, process, system` (process scraper enabled per project decision). Scraper factories live behind contrib's `internal/`, so we configure via a `confmap.Conf` and round-trip through `Config.Unmarshal` — documented in code.
  - [x] `collection_interval` set from the passed interval
  - [x] `Start(ctx, host)` / `Shutdown(ctx)` exposed (receiver.Metrics satisfies component.Component)
- [x] `internal/pipeline/pipeline.go`:
  - [x] `Pipeline` struct owning scraper + tap + exporter
  - [x] `Start(ctx)`, `Shutdown(ctx)` — exporter first up, scraper first down
  - [x] `SetInterval(ctx, d) error` — shut scraper, rebuild, restart. Brief data gap acknowledged in code comment.
  - [x] Bonus: `SetPaused(ctx, paused)` for the dashboard `p` keybind in Stage 6.
- [x] Smoke test: `cmd/pipeline-smoketest/main.go` runs scraper → tap → exporter for `--duration` (default 30s), prints stats snapshot, shuts down cleanly. `--dry-run` swaps the endpoint for a local capture server.

### 🛑 HUMAN CHECKPOINT 4

Human verifies:
- 30 seconds of host metrics arrive in Axiom (CPU, memory, network, etc. all present)
- `host.name` and other resource attributes are populated (if missing, note as TODO for Stage 7 — don't fix here)
- Stats snapshot shows non-zero `pointsScraped`, `pointsSent`, `bytesSent`, and a non-empty latency series
- Clean shutdown leaves no goroutines hanging (`go test -run TestPipelineShutdown -race` if you add one, otherwise eyeball)
- Delete the smoketest binary after verification

---

## Stage 5 — Startup validation ping

- [x] In `pipeline.Validate(ctx, cfg *config.Config) error`:
  - [x] Builds a one-shot OTLP exporter with retries disabled and a 10s timeout so the failure surfaces fast
  - [x] Sends an empty `pmetric.Metrics` (zero resource metrics)
  - [x] Returns nil on success, wraps the error with endpoint / dataset / masked-token context on failure
- [x] Accepts that an empty payload may be rejected by Axiom — error is surfaced verbatim, no silent downgrade.
- [ ] Validation runs before the dashboard starts; failure shows the error and offers `r` to reconfigure or `q` to quit. *(Wired into the TUI in Stage 6; the function itself is in place.)*

### 🛑 HUMAN CHECKPOINT 5

Human verifies:
- Validation runs at startup with a correct config and succeeds (or fails loudly with a clear message)
- Bad token → clear auth error
- Bad dataset → clear dataset error
- Unreachable endpoint → clear network error
- If empty payload turns out to be rejected by Axiom, **stop and confirm with human** whether to fall back to a 1-point synthetic gauge, per project ground rule.

---

## Stage 6 — TUI dashboard

Now we assemble the actual interface.

### Layout (at 80×24 minimum, scale up gracefully)

```
┌─ AXIOM-HOSTMETRICS ─────────────────────────────────── ● connected ─┐
│  ___      _                  _____ _   _ ___                │
│ |   _ \\ /_/ ... ASCII banner here ...                       │
│                                                             │
│ Dataset: my-dataset    Endpoint: us-east-1.aws.edge.axiom.co│
│ Token:   xaat-••••1234 Interval: 10s   [PAUSED?]            │
├─────────────────────────────────────────────────────────────┤
│ Points/sec (last 2m)                                        │
│  ▁▂▃▅▆▇█▇▆▅▃▂▁▂▃▅...  current: 42.0/s  total: 12,840       │
│                                                             │
│ Export latency  p50: 38ms   p95: 124ms                      │
│ Bytes sent:     1.4 MB      Exports: 128   Errors: 0        │
├─────────────────────────────────────────────────────────────┤
│ Log (last 6)                                                │
│  10:42:01 INFO  scrape ok (42 points)                       │
│  10:42:11 INFO  export ok (1.2KB, 38ms)                     │
│  ...                                                        │
├─────────────────────────────────────────────────────────────┤
│  q quit │ p pause │ j/k rate │ r reconfigure │ ? help       │
└─────────────────────────────────────────────────────────────┘
```

### Tasks

- [x] `internal/tui/app.go`: root `AppModel` with states `wizard`, `validating`, `validationFailed`, `dashboard`, `shuttingDown`. Transitions match the plan; `validationFailed` accepts `r` (reconfigure) and `q` (quit). Reconfigure from the dashboard sends `reconfigureReadyMsg` after the pipeline shutdown command completes so model mutation stays on the main goroutine.
- [x] Dashboard view (rendered inline in `app.go` rather than a separate file — single-screen app, no benefit to splitting):
  - [x] Bold title + status dot (no multi-line ASCII banner; one line is plenty for an 80-col target)
  - [x] Status dot color via lipgloss: gray (connecting), green (healthy), orange (retrying), red (failed)
  - [x] Dataset / endpoint / masked-token (`xaat-••••<last4>`) / interval / `[PAUSED]` flag
  - [x] Sparkline via `ntcharts/sparkline`; current rate + total alongside
  - [x] Stats row: p50, p95, bytes, exports, errors
  - [x] Log pane sized to fit terminal height (clamped ≥ 5 lines)
  - [x] Footer with keybind hints
- [x] `internal/tui/keys.go` using `bubbles/key`:
  - [x] `q`, `ctrl+c` → quit (`shutdownAndQuit` cmd sequences pipeline.Shutdown then tea.Quit). `q` is only active outside the wizard so it can be typed in field values.
  - [x] `p` → toggle pause (calls `pipeline.SetPaused`)
  - [x] `j`, `down` → interval +1s (max 60s); `k`, `up` → interval −1s (min 1s)
  - [x] `r` → reconfigure (shut pipeline → wizard → save → validate → restart)
  - [x] `c` → clear stats counters and log buffer
  - [x] `?` → toggle help overlay
- [x] Ticks: render at 100 ms (`renderTickMsg`) reads `stats.Snapshot()` and redraws; rate at 1 Hz (`rateTickMsg`) calls `agg.Tick(now)` for the sparkline buffer. Both schedule themselves; pipeline goroutines are untouched.
- [x] Help overlay: `lipgloss.Place`-centered rounded-bordered box listing keybinds.
- [x] Resize: `tea.WindowSizeMsg` updates `width/height`, recomputes sparkline width, reflows. Renders at 80×24 in tests; verified shape via `TestDashboardView_RenderShape`.

### 🛑 HUMAN CHECKPOINT 6

Human verifies:
- End-to-end run from a clean machine (no config file) walks through wizard, validation, dashboard
- All keybinds work
- Sparkline animates
- Pausing actually stops exports (verify in Axiom)
- Rate changes take effect (visible as cadence change in points/sec sparkline)
- Resize works without garbling
- `Ctrl+C` and `q` both exit cleanly

---

## Stage 7 — Polish & robustness

- [x] `internal/logging/logging.go`:
  - [x] Persistent log file at `$XDG_STATE_HOME/axiom-hostmetrics/log`
  - [x] Rotate at 5 MB, keep last 3 files
  - [x] All `stats.Log(...)` calls also write here via `Aggregator.SetOnLog`
  - [x] **Never** log the token: any line containing `xaat-` is dropped on write as a defensive guard
- [x] Graceful shutdown:
  - [x] On quit, show a "Flushing pending exports…" screen
  - [x] Call `pipeline.Shutdown(ctx)` with a 5s timeout
  - [x] Print final summary (exports, errors, points, bytes) to stderr on exit
- [x] `--reconfigure` CLI flag forces the wizard even if config exists
- [ ] Self-metrics footer (optional, nice-to-have) — **skipped**: optional per the plan, and the existing dashboard is already information-dense at 80×24.
- [x] Connection retry indicator: meteredConsumer tracks consecutive failures; `≥3` flips state to `Retrying` (orange dot), `≥10` to `Failed` (red dot), one success resets to `Healthy` (green dot).
- [x] Final `README.md`:
  - [x] What it does, sample dashboard render
  - [x] Install / build instructions
  - [x] Config file location and schema
  - [x] Env vars
  - [x] Keybinds table
  - [x] Known limitations (interval change causes a brief gap; empty validation ping behavior; host.name not populated)

### 🛑 HUMAN CHECKPOINT 7 (final)

Human verifies:
- Log file exists, rotates, doesn't contain the token
- `--reconfigure` flag works
- Repeated failures show the right state transitions
- README is accurate
- Binary runs on the human's actual target machine (not just dev box)
- `go build -trimpath -ldflags='-s -w' ./cmd/axiom-hostmetrics` produces a working release binary

---

## Non-goals (do not implement)

- Multi-host coordination
- Headless / daemon mode
- Logs or traces export (metrics only)
- Dry-run / stdout sink (project decision: send to Axiom directly)
- Numeric preset keys (`1`–`9` for interval)
- Web UI, gRPC API, or any remote control surface
- Custom scraper subsets or per-scraper toggles in v1 (all default scrapers on)

## Open items to surface to the human, not to guess at

- Exact Axiom OTLP header names (verify against current docs in Stage 3)
- Whether truly-empty validation payloads are accepted by Axiom (decide in Stage 5)

## Definition of done

All seven checkpoints passed, README written, release binary builds, and a 10-minute soak run shows steady metric flow into Axiom with zero error count and no goroutine leaks on shutdown.
