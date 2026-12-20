# docdemo

View assembly uses `WithViewConfig` (with `WithViewFuncs` for trusted helpers such as pagination).
`make:resource` is the primary generator; `make:crud` is a compatibility alias.
Validation rules use `FromRulesE` (or `validate` labels); `FromRules` is kept for migration only.
Legacy view wiring `WithTemplates` is Deprecated (kept for 1.x compatibility, mutually exclusive with `WithViewConfig`).
