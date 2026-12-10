package risego

// Handler 是框架唯一合法的 handler 形态（D09/文档 03 §3.1）。
type Handler func(ctx *Context) error

// Middleware 中间件形态（文档 03 §10）：MUST return next(ctx) 严格单链。
type Middleware func(next Handler) Handler

func chain(mws []Middleware, h Handler) Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}
