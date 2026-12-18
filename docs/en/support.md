# Support & Version Policy

See `SUPPORT.md` for the authoritative support window and SLA, and `SECURITY.md` for vulnerability
reporting.

- Current stable line: v1.7.x (full security support).
- Previous minor (v1.6.x): Critical/High security fixes only.
- Go minimum: 1.27 (1.27 is intentionally kept as the minimum; no support for older Go; CI pins 1.27.x with `GOTOOLCHAIN=local` for full quality/integration gates, macOS `-short` unit tests and Windows build; minimum version changes require explicit minor-review decision).
- 1.x follows SemVer: no breaking API changes; removals/renames only in a major release with ADR and
  migration notes (see ADR-031).
- LTS branches are explicitly declared in `docs/release-checklist.md` by maintainers.
