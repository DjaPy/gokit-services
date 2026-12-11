# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/) (pre-1.0.0 —
see the versioning policy in `agent.md`).

## [Unreleased]

## [0.8.0] - 2026-12-11

### Changed
- **BREAKING**: `entrypoint` — the default (non-grouped) mode now runs the shutdown sequence
  in the same order as `WithShutdownGroups`: bounded `PreStop` hooks run while service
  contexts are still alive (previously the contexts were canceled first, so a PreStop hook
  could not serve a final request), and `PostStop` hooks are bounded by the shutdown timeout
  instead of running with `context.Background()` (previously a hanging hook blocked `Run`
  forever). Applications relying on the old simple-mode ordering must re-check their PreStop
  hooks.
- **BREAKING**: `http/server` — `WriteTimeout` now defaults to 0 (no timeout) so streaming
  responses (SSE, long polling) are not cut off after 10s; slow-reader protection comes from
  `ReadHeaderTimeout`. Applications that relied on the implicit 10s cap without setting
  `WithWriteTimeout` must now set it explicitly.
- `http/server` — the `http_handler` metric label falls back to `r.URL.Path` when
  `r.Pattern` is empty, so requests served by non-ServeMux handlers are no longer collapsed
  into a single `""` series.
- `periodic` — with `WithImmediateStart` the service now reports startup readiness before
  running the first invocation, so a slow first tick no longer delays the whole application's
  readiness under `entrypoint.WithStartupReadiness`.
- **BREAKING**: `retry` — `DefaultConfig` now enables backoff jitter within ±0.2, so
  instances restarted together do not retry in lockstep. Set `Jitter: 0` for the previous
  deterministic waits.
- `kafka` — `Probe` now checks every configured broker instead of failing on the first
  unreachable one.
- `example/orders-service` — migrated to the v0.7.0 lifecycle: `WithStartupReadiness`
  with an application readiness gate (`starting/serving/draining`), `WithShutdownGroups`
  for ordered shutdown, and `RunWithResult` for signal/cause reporting. With PostgreSQL
  enabled, schema preparation completes before API listeners open (`backendResource`
  initialize hooks), and worker tasks run with their own timeout decoupled from pool
  shutdown.

### Added
- `grpc/client` — `Probe` method: returns an error until the connection is ready. The client
  now also waits for real connectivity in `Start` before signaling readiness, so
  `WithStartupReadiness` no longer treats a lazy, unconnected channel as ready.

### Fixed
- `http/client` — `Do` caps the response body at `WithMaxResponseSize` (default 10MB)
  instead of reading unbounded bodies into memory.
- **BREAKING**: `kafka/consumer` — `kafka_consume_lag` changed semantics: it is now computed
  per topic from the group's committed offsets and partition high-watermarks. Previously it
  used `Reader.Stats()`, whose `Topic` field is empty for group readers, collapsing every
  series into the label `topic=""` and reporting a reader-wide aggregate. Dashboards and
  alerts grouping by the old empty label must be updated.
- `kafka/consumer` — graceful shutdown actually completes in-flight work: `Stop` now drains
  running handlers (the internal pool is created with `WithDrainOnStop`) and commits their
  offsets on a context that survives the `Start` context's cancellation. Previously the
  commit used the already-canceled `Start` context, so every successfully handled message
  finishing after shutdown began lost its commit and was redelivered after rebalance.
- `kafka/consumer` — `Stop` works whether or not the `Start` context has been canceled: it
  cancels consumption itself before draining, mirroring the self-sufficient `Stop` contract
  of `http/server` and `grpc/server`.
- `kafka/producer` — `Stop` now respects its context: `Writer.Close` runs bounded by ctx
  instead of potentially blocking past the shutdown deadline.

## [0.7.0] - 2026-11-24

### Added
- `entrypoint.WithStartupReadiness` waits for every registered service to report startup
  readiness before running `PostStart`. Built-in lifecycle components implement
  `service.ReadyService` and continue to support `Start(ctx)`.
- `entrypoint.WithFailOnUnexpectedExit` treats a service returning `nil` before shutdown
  as a failure and stops the remaining services.
- `entrypoint.WithShutdownGroups` lets applications define the order in which service groups stop.
  `PreStop`, service shutdown, and `PostStop` each get their own timeout budget in this mode.
- `entrypoint.RunWithResult` reports the triggering OS signal, the cause, and cleanup errors
  separately. `Run(ctx)` retains its existing return behavior.

### Fixed
- `entrypoint` handles shutdown requests during `PreStart` and `PostStart`. It cancels the
  active hook context and cleans up services that have already started.
- `grpc/server` returns unexpected `Serve` errors to the caller.

## [0.6.1] - 2026-11-22

### Fixed
- `entrypoint` runs the shutdown sequence after a `PostStart` hook fails and
  returns the hook error after cleanup.

## [0.6.0] - 2026-08-06

### Added
- `grpc/server` and `grpc/client` now collect Prometheus metrics out of the box via built-in
  unary and stream interceptors, mirroring `http/server`. New options `WithAppName` and
  `WithPrometheusRegisterer` on both. Metrics: `grpc_server_handled_total`,
  `grpc_server_handling_seconds`, `grpc_server_requests_inflight` (server) and the matching
  `grpc_client_*` (client), labeled `grpc_service` (app name), `grpc_type` (unary /
  client_stream / server_stream / bidi_stream), `grpc_method` (full RPC method) and `grpc_code`.
  The interceptors run outermost, so any interceptors passed via `WithServerOptions` /
  `WithDialOptions` are still timed and counted.

## [0.5.0] - 2026-07-25

### Changed
- **BREAKING**: all library packages moved under `pkg/`. `example/` and `docs/` stay at the
  repo root. The module path and versioning are unchanged, but every import path gains a
  `pkg/` segment — update imports accordingly:

  | Old path | New path |
  |----------|----------|
  | `github.com/DjaPy/gokit-services/core/…` | `github.com/DjaPy/gokit-services/pkg/core/…` |
  | `github.com/DjaPy/gokit-services/http/…` | `github.com/DjaPy/gokit-services/pkg/http/…` |
  | `github.com/DjaPy/gokit-services/grpc/…` | `github.com/DjaPy/gokit-services/pkg/grpc/…` |
  | `github.com/DjaPy/gokit-services/kafka/…` | `github.com/DjaPy/gokit-services/pkg/kafka/…` |
  | `github.com/DjaPy/gokit-services/dbservice` | `github.com/DjaPy/gokit-services/pkg/dbservice` |
  | `github.com/DjaPy/gokit-services/redisservice` | `github.com/DjaPy/gokit-services/pkg/redisservice` |
  | `github.com/DjaPy/gokit-services/healthserver` | `github.com/DjaPy/gokit-services/pkg/healthserver` |
  | `github.com/DjaPy/gokit-services/periodic` | `github.com/DjaPy/gokit-services/pkg/periodic` |
  | `github.com/DjaPy/gokit-services/workerpool` | `github.com/DjaPy/gokit-services/pkg/workerpool` |

  Package names, public APIs, signatures and metrics are unchanged — only the paths move.
- **BREAKING**: `service.Shutdown.Stop` drops its `cause error` parameter — the signature is
  now `Stop(ctx context.Context) error`. No implementation ever consumed `cause`, and the
  reason shutdown began is already available as `entrypoint.Run`'s return value. Update any
  `Stop(ctx, cause)` implementations and calls to `Stop(ctx)`.
- `http/server` — on context cancellation `Start` now drains in-flight requests without a
  deadline of its own; the shutdown deadline is supplied by `Stop`'s context, mirroring
  `grpc/server`. Previously the ctx-cancel path applied a hardcoded 5s timeout. Standalone
  callers relying on ctx cancellation alone now get an unbounded graceful drain — call
  `Stop(ctx)` with a deadline (or run under `entrypoint`) to bound it.

### Fixed
- `http/server` — `entrypoint.WithShutdownTimeout` now actually governs HTTP server shutdown.
  Previously `Start`'s ctx-cancel handler won the race against `Stop` and applied a hardcoded
  5s deadline, so the configured timeout was ignored. `Stop` now bounds the graceful drain by
  forcing connections closed (`server.Close`) when its context expires.
- `http/server` — fixed a goroutine leak: `Start`'s shutdown watcher blocked forever on
  `ctx.Done()` when the server was stopped via `Stop` without the context being canceled. It
  is now released when `Serve` returns.

## [0.4.1] - 2026-07-21

### Fixed
- `grpc/server` — `Stop` now handles an already-expired context deterministically:
  when `ctx.Err() != nil` it performs a forced stop immediately and returns the
  context error instead of taking the graceful path. Previously a graceful stop of
  a server with no active connections completed instantly and could win the race in
  the `select` against `ctx.Done()`, so `Stop` occasionally returned `nil` instead
  of the context error.

## [0.4.0] - 2026-07-20

### Changed
- **BREAKING**: package layout reorganized — transports are grouped by protocol
  (following the `kafka/` model), and the contract/orchestration layer is moved into
  `core/`. Behavior, public APIs, signatures, and metrics are unchanged — only the
  import paths need updating:

  | Old path | New path |
  |----------|----------|
  | `github.com/DjaPy/gokit-services/service` | `github.com/DjaPy/gokit-services/core/service` |
  | `github.com/DjaPy/gokit-services/entrypoint` | `github.com/DjaPy/gokit-services/core/entrypoint` |
  | `github.com/DjaPy/gokit-services/httpserver` | `github.com/DjaPy/gokit-services/http/server` |
  | `github.com/DjaPy/gokit-services/httpclient` | `github.com/DjaPy/gokit-services/http/client` |
  | `github.com/DjaPy/gokit-services/grpcserver` | `github.com/DjaPy/gokit-services/grpc/server` |
  | `github.com/DjaPy/gokit-services/grpcclient` | `github.com/DjaPy/gokit-services/grpc/client` |

  The `service` and `entrypoint` package names are preserved (only the path changes).
  The transport subpackages are now named `server`/`client` — importing them with
  aliases (`httpsrv`, `httpcli`, `grpcsrv`, `grpccli`) is recommended to avoid name
  collisions and the clash with stdlib `net/http`. `kafka/` and the infrastructure
  services (`healthserver`, `periodic`, `workerpool`, `dbservice`, `redisservice`)
  are unaffected.

## [0.3.0] - 2026-07-18

### Added
- `dbservice` — managed PostgreSQL connection pool (`pgxpool`) implementing
  `service.Service`/`Shutdown`/`Prober` with retry-backed startup and polled pool metrics
- `kafka` — shared package with Kafka dialer/probe and TLS + SASL (PLAIN, SCRAM-SHA-256/512)
- `kafka/producer` — managed Kafka producer (`Produce`/`ProduceBatch`, compression, write
  timeout, max attempts)
- `kafka/consumer` — managed Kafka consumer group with bounded worker-pool dispatch,
  at-least-once commit, per-handler timeout, and fetch backoff
- `redisservice` — managed Redis client (`go-redis/v9`) with retry-backed startup and polled
  pool metrics
- `example/orders-service` — PostgreSQL store backend (`ORDERS_STORE=postgres`), opt-in Redis
  read-through cache (`ORDERS_REDIS=on`) and Kafka event publishing/consumption (`ORDERS_KAFKA=on`)
- Integration test infrastructure — Postgres/Kafka/Redis service containers in `ci.yml` and
  `docker-compose.test.yml`, plus `just test-infra-up`/`test-integration`/`test-infra-down`;
  tests skip when `TEST_POSTGRES_DSN`/`TEST_KAFKA_BROKERS`/`TEST_REDIS_DSN` are unset

### Changed
- `example/orders-service` — `Store` is now an interface with in-memory and Postgres backends
  (in-memory remains the default); dashboard UI redesign

## [0.2.0] - 2026-07-11

### Added
- `example/orders-service` — a runnable example microservice combining every gokit-services
  primitive (`entrypoint`, `httpserver`, `httpclient`, `grpcserver`, `grpcclient`,
  `healthserver`, `periodic`, `workerpool`): an in-memory order store exposed over both REST
  and gRPC, async order confirmation via `workerpool`, a `periodic` job that expires stale
  orders and gates `healthserver` readiness, and an htmx dashboard that exercises all of it
  over real network calls (`httpclient` for REST/health, a live `grpcclient` connection for gRPC)

## [0.1.1] - 2026-07-10

### Fixed
- `release.yml` failed on every tag push (including `v0.1.0`) because `ci.yml` didn't declare
  `workflow_call` — no GitHub Release was ever created for `v0.1.0`
- `justfile` bump/release recipes referenced a non-existent `.version` file — switched to
  `git describe --tags` as the sole version source

## [0.1.0] - 2026-07-10

### Added
- `entrypoint` — service lifecycle management: SIGINT/SIGTERM, lifecycle hooks, graceful shutdown
- `httpserver` — HTTP server with Prometheus metrics and panic recovery
- `httpclient` — HTTP client with a middleware chain and generic `Do[T]`
- `grpcserver` — managed gRPC server (`service.Service` + `service.Shutdown`)
- `grpcclient` — managed gRPC client (`service.Service` + `service.Shutdown`)
- `healthserver` — `/healthz` and `/readyz` endpoints with concurrent `service.Prober` polling
- `periodic` — periodic background service (overlapping/non-overlapping modes)
- `workerpool` — bounded goroutine pool with backpressure via `Submit(ctx, task)`
- `service` — base interfaces `Service`, `Shutdown`, `Prober`

[Unreleased]: https://github.com/DjaPy/gokit-services/compare/v0.7.0...HEAD
[0.7.0]: https://github.com/DjaPy/gokit-services/compare/v0.6.1...v0.7.0
[0.6.1]: https://github.com/DjaPy/gokit-services/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/DjaPy/gokit-services/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/DjaPy/gokit-services/compare/v0.4.1...v0.5.0
[0.4.1]: https://github.com/DjaPy/gokit-services/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/DjaPy/gokit-services/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/DjaPy/gokit-services/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/DjaPy/gokit-services/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/DjaPy/gokit-services/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/DjaPy/gokit-services/releases/tag/v0.1.0