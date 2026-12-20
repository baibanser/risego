# Error Model

One error type across the framework (`github.com/baibanser/risego/v2/errs`):

```text
type Error struct {
	Code    string         // business code, e.g. "user.not_found"
	Status  int            // suggested HTTP status
	Message string         // human message (i18n-ready)
	Meta    map[string]any
	cause   error          // internal chain, never leaked to responses
}
```

## Sentinels

`ErrInvalid(422)` `ErrNotFound(404)` `ErrUnauthorized(401)` `ErrForbidden(403)`
`ErrConflict(409)` `ErrRateLimited(429)` `ErrTimeout(504)` `ErrInternal(500)`,
plus component sentinels `ErrMiss(404)`, `ErrUniqueViolation(409)`, `ErrDeadlock(409)`,
`ErrPayloadTooLarge(413)` (codes `cache.miss`, `db.unique_violation`, `db.deadlock`, `payload_too_large`).

`errors.Is` compares by business code; `Wrap` keeps the cause chain (logs only).

## Mapping (default)

| Source | Code | HTTP |
| --- | --- | --- |
| `*validate.Errors` | `invalid_argument` | 422 + field details |
| `*errs.Error` | its code | its status |
| `context.Canceled` | `client_closed` | no body |
| unknown | `internal_error` | 500 (generic text) |

Production responses never contain SQL, stack traces, or internal error strings.

## Business codes

`<module>.<reason>`, lowercase dot-separated, stable (`user.not_found`,
`order.already_paid`). Register new codes in the project docs.
