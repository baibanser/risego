# Observability & Operations

- **Logging**: `slog`; `AccessLog` records method/path/status/duration_ms/error_code/user_id and
  `request_id`/`trace_id`. Secrets are redacted (S18); request bodies are never logged.
- **Metrics**: Prometheus names are frozen (`risego_http_requests_total`, DB/cache/queue/schedule
  metrics). `middleware.Metrics` uses the final mapped status code; unknown HTTP methods are
  normalized to `OTHER` to bound cardinality. Starter `/metrics` is only registered when
  `METRICS_TOKEN` is set and requires bearer auth; otherwise it is not exposed.
- **Tracing**: `middleware.Trace` extracts W3C `traceparent`, starts an OTel server span and exposes
  `X-Trace-Id`/`Context.TraceID()`/logger `trace_id`. Queue jobs carry `trace_id` end to end.
- **Health**: `/healthz` liveness and `/readyz` readiness (DB ping via `WithDB`, custom checks via
  `WithHealthChecks`); readiness errors are sanitized.
- **Audit**: `audit.Middleware` emits structured events (action/resource/status/user/IP) to a `Sink`; async buffers drain on App Shutdown `StageFlush`, and sink/observer panics are isolated (observers may be called concurrently).
- **Lifecycle**: staged graceful shutdown (`AfterRequests → Scheduler → Queue → Flush → Close`) with a
  shared timeout budget; injected `WithListener` listeners are closed on shutdown.
- **Performance**: see `docs/performance.md`; run `go test -tags stress ./ -run TestStressHTTP -v`.
- OTel metrics decision: Prometheus remains the single metric registry; bridge via Prometheus
  exporter/Collector instead of double instrumentation.
