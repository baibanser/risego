package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/session"
)

// sessionSaveTimeout 会话保存写入的独立超时预算（脱离请求取消，防止客户端断开丢更新）。
const sessionSaveTimeout = 5 * time.Second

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
			// 客户端断开/请求取消不应导致会话写入失败：脱离原 ctx 取消并设 5s 短超时。
			saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), sessionSaveTimeout)
			// Cookie 经缓冲 Response.Header 写出（ADR-082）：先随缓冲响应提交；
			// 流式响应已 commit 时不再写 Cookie header（仅保存会话数据）。
			saveHeader := ctx.Response().Header()
			if ctx.ResponseCommitted() {
				saveHeader = make(http.Header)
			}
			serr := s.Save(saveCtx, sessionHeaderWriter{h: saveHeader})
			cancelSave()
			if serr != nil {
				conflict := errors.Is(serr, errs.ErrConflict)
				switch {
				case err == nil && conflict && s.DataChanged() && !c.IgnoreSaveConflict:
					// v1.7.7 P2-12：业务数据变更且 CAS 重试耗尽 → 返回明确 conflict，
					// 不再静默丢弃会话更新（可由 IgnoreSaveConflict 显式降级回旧行为）。
					ctx.Logger().Error("session save conflict", "msg", serr.Error(), "conflict", true)
					err = serr
				case err == nil && !conflict:
					err = serr
				default:
					// 仅 LastSeen 续期冲突可安全忽略；handler 自身错误优先。
					ctx.Logger().Error("session save failed", "msg", serr.Error(),
						"conflict", conflict)
				}
			}
			return err
		}
	}
}

// sessionHeaderWriter 将 Session.Save 的 Set-Cookie 写入缓冲响应 Header（不直接写原始 Writer）。
type sessionHeaderWriter struct {
	h http.Header
}

func (w sessionHeaderWriter) Header() http.Header         { return w.h }
func (w sessionHeaderWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w sessionHeaderWriter) WriteHeader(int)             {}
