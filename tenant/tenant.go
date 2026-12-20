// Package tenant 提供多租户隔离的底层租户 ID 与 context 传播辅助（ADR-048）。
//
// 该包不依赖根包 risego，可被 orm/cache/queue/idempotency/auth/middleware 单向引用。
// 缺失/非法租户 MUST fail-closed，不得回退到默认租户。
package tenant

import (
	"context"
	"regexp"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// ID 租户标识（安全字符集，长度 1..128 字节）。
type ID string

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// Validate 校验租户 ID：非空、<=128 字节、字符仅 A-Za-z0-9_.- 且首字符字母/数字。
func Validate(id ID) error {
	s := string(id)
	if s == "" {
		return errs.NewError("invalid_argument", "tenant: 租户 ID 不能为空")
	}
	if len(s) > 128 {
		return errs.NewError("invalid_argument", "tenant: 租户 ID 长度超过 128 字节")
	}
	if !idRe.MatchString(s) {
		return errs.NewError("invalid_argument", "tenant: 租户 ID 含非法字符（仅允许 A-Za-z0-9_.-）")
	}
	return nil
}

type ctxKey struct{}

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// WithID 把已校验的租户 ID 写入 context；空 ID 不写入（返回原 ctx）。
func WithID(ctx context.Context, id ID) context.Context {
	ctx = normalizeContext(ctx)
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, ctxKey{}, id)
}

// FromContext 读取租户 ID；不存在或为空返回 false。
func FromContext(ctx context.Context) (ID, bool) {
	if ctx == nil {
		return "", false
	}
	id, _ := ctx.Value(ctxKey{}).(ID)
	if id == "" {
		return "", false
	}
	return id, true
}

// Require 读取并校验租户 ID；缺失/非法返回 unauthorized（HTTP 401）fail-closed。
func Require(ctx context.Context) (ID, error) {
	id, ok := FromContext(ctx)
	if !ok {
		return "", errs.NewError("unauthorized", "tenant: 缺少租户上下文", errs.WithStatus(401))
	}
	if err := Validate(id); err != nil {
		return "", errs.NewError("unauthorized", "tenant: 租户上下文非法", errs.WithStatus(401))
	}
	return id, nil
}

// Scope 构造幂等 scope：<tenantID>[:<part>...]，分段均须合法且总长 <=128 字节。
// 分段禁止冒号，避免拼接歧义；无 parts 时返回租户 ID 本身。
func Scope(id ID, parts ...string) (string, error) {
	if err := Validate(id); err != nil {
		return "", err
	}
	segs := make([]string, 0, len(parts)+1)
	segs = append(segs, string(id))
	for _, p := range parts {
		if p == "" || !idRe.MatchString(p) {
			return "", errs.NewError("invalid_argument", "tenant: scope 分段非法或为空")
		}
		segs = append(segs, p)
	}
	out := strings.Join(segs, ":")
	if len(out) > 128 {
		return "", errs.NewError("invalid_argument", "tenant: scope 总长度超过 128 字节")
	}
	return out, nil
}

// UniqueKey 预留业务唯一键命名空间辅助：<tenantID>:<key>。
// key 非空且不含 NUL；队列/缓存等调用方仍需按各自长度上限校验结果。
func UniqueKey(id ID, key string) (string, error) {
	if err := Validate(id); err != nil {
		return "", err
	}
	if key == "" || strings.ContainsRune(key, 0) {
		return "", errs.NewError("invalid_argument", "tenant: unique key 不能为空或含 NUL")
	}
	return string(id) + ":" + key, nil
}
