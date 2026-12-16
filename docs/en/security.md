# Security & Identity

The S01–S20 security baseline is mapped to automated tests in `docs/security-checklist.md`.

- SQL: identifier allowlists + parameter binding everywhere (`WhereRaw` requires bound args).
- Passwords: Argon2id with parameter bounds; constant-time login comparison.
- JWT: HS256/RS256, alg allowlist, exp/nbf/leeway/aud checks, `kid` rotation and jti revocation hook.
- CSRF: double-submit token; skipped only for verified `TokenAuth` or safe methods. Multipart form
  fields and JSON header (`X-Csrf-Token`) are supported.
- Sessions: HttpOnly/Secure/SameSite/`__Host-` defaults, rotation on login, CAS merge retry; exhausted
  data-change conflicts return an explicit 409 (opt-out via `session.Config.IgnoreSaveConflict`).
- Uploads/static: extension + sniffing checks, size limits, `os.Root` symlink/traversal protection.
- OIDC (`auth/oidc`): authorization code + PKCE(S256), discovery/JWKS caches, RS*/ES* verification,
  iss/aud/exp/nbf/iat/nonce checks.
- MFA (`auth/mfa`): RFC 6238 TOTP with ±1 window and replay guard.
- Audit (`audit`): structured event middleware without request bodies; custom sinks supported.
- Reporting: use GitHub Security Advisories (see `SECURITY.md`), never public issues.
