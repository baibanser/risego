# Security & Identity

The S01–S20 security baseline is mapped to automated tests in `docs/security-checklist.md`.

- SQL: identifier allowlists + parameter binding everywhere (`WhereRaw` requires bound args).
- Passwords: Argon2id with parameter bounds; constant-time login comparison.
- JWT: HS256/RS256, alg allowlist, exp/nbf/leeway/aud checks, `kid` rotation and jti revocation hook.
  Revocation is callback-only (`WithRevocationCheck`); multi-instance deployments must provide a
  shared revocation source (for example Redis or the database).
- CSRF: double-submit token; skipped only for verified `TokenAuth` or safe methods. Multipart form
  fields and JSON header (`X-Csrf-Token`) are supported.
- Sessions: HttpOnly/Secure/SameSite/`__Host-` defaults, rotation on login, CAS merge retry; exhausted
  data-change conflicts return an explicit 409 (opt-out via `session.Config.IgnoreSaveConflict`).
- Uploads/static: extension + sniffing checks, size limits, `os.Root` symlink/traversal protection.
- OIDC (`auth/oidc`): authorization code + PKCE(S256), discovery/JWKS caches with `Cache-Control`
  max-age bounds, HTTPS-by-default endpoints (`AllowInsecureHTTP` for local tests), JWKS refresh
  cooldown/singleflight, RS*/ES* verification, iss/aud/exp/nbf/iat/nonce/azp checks.
  `LoginState`/`StateStore`/`MemoryStateStore`/`AuthCodeURLWithState` are optional helpers; callers
  must bind state/nonce to the browser session, consume once, and use a shared store in multi-instance
  deployments. `Callback` requires non-empty `code_verifier` and `nonce`.
- MFA (`auth/mfa`): RFC 6238 TOTP with ±1 window (opt-in `Config.Strict` for exact current step) and
  replay guard (use shared ReplayGuard across instances). No recovery/backup codes are generated;
  `MemoryReplayGuard` is single-instance only.
- RBAC (`auth/rbac`): `NewStoreWithCache` is deprecated and single-instance/single-Store only; use
  real-time `NewStore` in multi-instance deployments.
- Transactions/audit: `OnCommit` uses a default bounded executor (queue overflow falls back to
  degraded execution and logs a warning—never dropped, never blocking the commit path; V2.0/ADR-083
  bounds overflow goroutines to 64 by default via `database.WithOnCommitOverflowLimit(n)` (n>0 explicit,
  n<=0 resets to 64) and runs inline when exhausted; in-process best-effort only, use
  `queue.DispatchTx` for durable events); audit supports optional
  bounded async buffer, `audit.WithApp(app)` eager shutdown binding, `WithPath` redaction and
  `WithObserver` result hooks.
- Scaffolds: generated CRUD routes and `/admin` require authentication by default (shared
  `routes/auth.go requireAuth`, 401 otherwise), `per_page` is clamped to 1..100; starter `.env.example`
  uses `RISEGO_APP_ADDR` (legacy `APP_ADDR` fallback). ORM `Paginate`/`CursorPaginate` cap page size
  at 100 (`invalid_argument` above the limit).
- Audit (`audit`): structured event middleware without request bodies; custom sinks supported.
- Reporting: use GitHub Security Advisories (see `SECURITY.md`), never public issues.
