# Handlers & Context

The only handler shape:

```text
type Handler func(ctx *risego.Context) error
```

Responses are **buffered** and written after the handler returns (D09).
Returning a non-nil error discards the buffered response and maps through
the error handler.

```text
func (c *UserController) Show(ctx *risego.Context) error {
	id, err := ctx.ParamInt64E("id")
	if err != nil {
		return err // invalid_argument → 422
	}
	u, err := c.svc.Find(ctx, id)
	if err != nil {
		return err // *errs.Error → mapped envelope (404/409/…)
	}
	return ctx.Success("ok", u)
}
```

## Binding & validation

```text
type CreateUserRequest struct {
	Username string `json:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email"    validate:"required,email"`
}

func (c *UserController) Create(ctx *risego.Context) error {
	var req CreateUserRequest
	if err := ctx.Bind(&req); err != nil {
		return err // *validate.Errors → 422 with field details
	}
	return ctx.Created("created", req)
}
```

ThinkPHP string rules work through the adapter: `validate.FromRulesE(map[string]string{"username": "require|min:3"})` (returns an explicit error for unsupported rules; the legacy `FromRules` wrapper panics on error and is retained for compatibility only).

## Responses

`ctx.JSON(v)` (raw) vs `ctx.Success(msg, data)` (envelope `{"code","message","data"}`),
`Created/NoContent/Redirect/Download/View/Stream/SSE`. Streaming commits immediately.

## Services

Services take a stdlib `context.Context` first — pass the `*risego.Context` directly:

```text
func (s *UserService) Find(ctx context.Context, id int64) (*model.User, error)
```
