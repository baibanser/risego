# Middleware

Middleware signature: `func(next Handler) Handler`. Execution order is global → group → route.
Never implement `ctx.Next()`; always return `next(ctx)`.

Built-in middleware (key defaults):

| Middleware | Purpose |
| --- | --- |
| `Recover()` | panic → 500 envelope; stack to log only (S17) |
| `RequestID()` | per-request ID in `X-Request-Id` |
| `AccessLog(logger)` | one structured log per request with final status |
| `SecurityHeaders(opts...)` | default HSTS/CSP/Permissions-Policy/X-Frame-Options/nosniff |
| `CORS(opts)` | origin allowlist, preflight, exposed headers |
| `RateLimit(n, window)` / `RedisRateLimit` | token bucket per client IP (single or distributed) |
| `RequestTimeout(d)` | request context deadline → 504 |
| `BodyLimit(n)` | MaxBytesReader → 413 while reading body |
| `CSRF()` | double-submit token; skipped only for verified `TokenAuth` or safe methods |
| `Session(store, cfg)` | cookie session, idle/absolute timeout, CAS conflict handling |
| `Compress()` | zstd/gzip for buffered JSON/text responses only |
| `Trace()` | W3C `traceparent` extraction, OTel span, `X-Trace-Id` and logger trace_id |

`middleware.WrapHTTP(h)` and `ctx.ServeHTTP(h)` allow direct standard-library handlers
(`/metrics`, pprof) while preserving buffered headers, committed state and observability status.
