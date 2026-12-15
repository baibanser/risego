package middleware

import (
	"errors"
	"time"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/session"
)

// Session 会话中间件（总纲 §6.4）：
// 装载（Cookie → Store → 双超时校验）→ 装配 ctx.Session() → handler → 统一保存。
// Regenerate 产生的旧 ID 在保存阶段销毁（S05 会话固定攻击防护）；
// Cookie 属性由 session.Config 控制（S04）。
func Session(store session.Store, cfg session.Config) risego.Middleware {
	c := cfg.WithDefaults()
	// SEC-002：启动配置阶段强制校验，非法配置快速失败，不静默生成无效 Cookie。
	if err := c.Validate(); err != nil {
		panic("middleware: " + err.Error())
	}
	return func(next risego.Handler) risego.Handler {
		return func(ctx *risego.Context) error {
			cookieID := ""
			if ck, err := ctx.Request().Cookie(c.CookieName); err == nil {
				cookieID = ck.Value
			}
			s, err := session.Load(ctx, store, c, cookieID, time.Now().UTC())
			if err != nil {
				return err
			}
			ctx.SetSession(s)
			err = next(ctx)
			// 保存（含 Regenerate 旧 ID 销毁与 Set-Cookie）；
			// 已 commit 的流式响应无法再写 Set-Cookie，仅保存数据。
			if serr := s.Save(ctx, ctx.Writer()); serr != nil {
				if err == nil && !errors.Is(serr, errs.ErrConflict) {
					err = serr
				} else {
					// handler 已成功时，保存冲突不得把成功响应覆盖为 409（F-06）；
					// 非冲突保存错误仍按原逻辑上抛。
					ctx.Logger().Error("session save failed", "msg", serr.Error(),
						"conflict", errors.Is(serr, errs.ErrConflict))
				}
			}
			return err
		}
	}
}
