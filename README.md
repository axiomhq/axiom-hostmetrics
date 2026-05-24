# axiom-hostmetrics

A terminal UI that scrapes host metrics with the upstream OpenTelemetry
`hostmetricsreceiver` and ships them to [Axiom](https://axiom.co) via OTLP/HTTP.

Single-host, interactive-only. Metrics only — no logs, no traces, no daemon
mode. The dashboard is the application; closing the terminal closes the
pipeline.

```
axiom-hostmetrics   ● healthy
──────────────────────────────────────────────────────────────────────────
Dataset:   production   Endpoint: https://us-east-1.aws.edge.axiom.co
Token:     xaat-••••1234   Interval: 10s
──────────────────────────────────────────────────────────────────────────
Points/sec (2m)   current: 42.0/s   total: 12.8K
  ▁▂▃▅▆▇█▇▆▅▃▂▁▂▃▅
p50: 38ms   p95: 124ms   bytes: 1.4MB   exports: 128   errors: 0
──────────────────────────────────────────────────────────────────────────
Log
  10:42:01 INFO  pipeline started
  10:42:11 INFO  export ok
──────────────────────────────────────────────────────────────────────────
q quit · j/k rate · r reconfigure · ? help
```

## Install

Build from source (Go 1.22+):

```sh
go install github.com/axiomhq/axiom-hostmetrics/cmd/axiom-hostmetrics@latest
```

Or build a stripped release binary:

```sh
go build -trimpath -ldflags='-s -w' ./cmd/axiom-hostmetrics
```

## First run

Running with no config launches a wizard that asks for:

- **Dataset** — the destination Axiom dataset (must match `[a-zA-Z0-9_-]+`)
- **Token** — an Axiom Advanced API Token, `xaat-…`
- **Endpoint** — pick US East, EU Central, or supply a custom URL

The wizard saves to `$XDG_CONFIG_HOME/axiom-hostmetrics/config.toml`
(`~/.config/axiom-hostmetrics/config.toml` on most systems) with mode `0600`.

To force the wizard on a subsequent run, pass `--reconfigure`.

## Config

```toml
version  = 1
dataset  = "my-dataset"
endpoint = "https://us-east-1.aws.edge.axiom.co"
token    = "xaat-..."
# interval omitted when it matches the default (10s)
```

Interval must be between `1s` and `60s`. The `interval` line is omitted when
it equals the default so the file stays minimal.

### Environment overrides

| Variable          | Overrides       |
| ----------------- | --------------- |
| `AXIOM_TOKEN`     | `token`         |
| `AXIOM_DATASET`   | `dataset`       |
| `AXIOM_ENDPOINT`  | `endpoint`      |

Env vars are applied after the file loads. An empty env var does not
override.

## Keybinds

| Key            | Action                                       |
| -------------- | -------------------------------------------- |
| `q`, `ctrl+c`  | Quit (waits up to 5s for pending exports)    |
| `k`, `↑`       | Slower — interval +1s (max 60s)              |
| `j`, `↓`       | Faster — interval −1s (min 1s)               |
| `r`            | Reconfigure — re-enter the wizard            |
| `?`            | Toggle help overlay                          |

## What it sends

All ten default `hostmetricsreceiver` scrapers are enabled: `cpu, load,
memory, disk, filesystem, network, paging, processes, process, system`.

Wire format:

- `POST <endpoint>/v1/metrics`
- `Authorization: Bearer <token>`
- `X-Axiom-Dataset: <dataset>`
- OTLP protobuf body, compressed with zstd

## Persistent log

In addition to the in-memory log buffer rendered in the TUI, axiom-hostmetrics
appends to `$XDG_STATE_HOME/axiom-hostmetrics/log`, rotating at 5 MB and
keeping three prior generations (`log.1`, `log.2`, `log.3`). Lines containing
the token-prefix `xaat-` are dropped on write as a defensive guard — the
file never receives a raw or masked token.

If the log file cannot be opened, the warning is printed to stderr at
startup and the TUI continues without persistent logging.

## Known limitations

- **Interval change causes a brief gap.** `SetInterval` shuts the scraper,
  rebuilds it with the new interval, and restarts it. The gap is typically
  a few milliseconds; the exporter is not interrupted.
- **Empty validation ping.** Startup validation sends an empty OTLP payload
  to confirm endpoint / token / dataset are accepted before the dashboard
  starts. This works against Axiom today; if a future server-side change
  begins rejecting empty payloads, the failure is surfaced verbatim with
  `r`/`q` offered — there is no silent downgrade to a synthetic point.
- **Resource attributes.** The host-metrics receiver alone does not
  populate `host.name`. Adding the `resourcedetection` processor is a
  natural follow-up.

## Examples

The `examples/` directory contains small CLI utilities used during
development that are still useful for ad-hoc diagnostics:

- `examples/exporter-smoketest` — sends one synthetic gauge through the
  OTLP exporter; defaults to a local capture server.
- `examples/pipeline-smoketest` — runs the full receiver → tap → exporter
  pipeline for a fixed duration.
- `examples/validate-smoketest` — exercises `pipeline.Validate` to confirm
  endpoint / token / dataset acceptance.
