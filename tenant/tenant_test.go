package tenant_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/tenant"
)

func codeOf(err error) string {
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestValidateAndContext(t *testing.T) {
	valid := []tenant.ID{"t1", "tenant-a", "org.acme_1"}
	for _, id := range valid {
		if err := tenant.Validate(id); err != nil {
			t.Fatalf("合法租户 %q 校验失败: %v", id, err)
		}
	}
	invalid := []tenant.ID{"", "bad id", "bad:id", "租户", tenant.ID(strings.Repeat("a", 129)), "-dash", "a/b"}
	for _, id := range invalid {
		if err := tenant.Validate(id); codeOf(err) != "invalid_argument" {
			t.Fatalf("非法租户 %q 应 invalid_argument: %v", id, err)
		}
	}
	if _, ok := tenant.FromContext(tenant.WithID(context.Background(), "")); ok {
		t.Fatal("空 ID 不应写入 context")
	}
	ctx := tenant.WithID(context.Background(), "tenant-a")
	id, ok := tenant.FromContext(ctx)
	if !ok || id != "tenant-a" {
		t.Fatalf("FromContext 不符: %q %v", id, ok)
	}
	bgCtx, err := tenant.Require(context.Background())
	if codeOf(err) != "unauthorized" {
		t.Fatalf("缺失租户 Require 应 unauthorized: %q %v", bgCtx, err)
	}
	if got, err := tenant.Require(ctx); err != nil || got != "tenant-a" {
		t.Fatalf("Require 失败: %q %v", got, err)
	}
	// 非法值即使直接写入私有 key 路径也不可达；nil context 安全（用变量避免 lint SA1012）
	var nilCtx context.Context
	if _, ok := tenant.FromContext(nilCtx); ok {
		t.Fatal("nil ctx 应返回 false")
	}
	if got := tenant.WithID(nilCtx, "tenant-nil"); got == nil {
		t.Fatal("WithID(nil ctx) 应返回有效 context")
	} else if id, ok := tenant.FromContext(got); !ok || id != "tenant-nil" {
		t.Fatalf("WithID(nil ctx) 结果不符: %q %v", id, ok)
	}
}

func TestScopeAndUniqueKey(t *testing.T) {
	got, err := tenant.Scope("tenant-a")
	if err != nil || got != "tenant-a" {
		t.Fatalf("无额外分段 scope: %q %v", got, err)
	}
	got, err = tenant.Scope("tenant-a", "order", "v1")
	if err != nil || got != "tenant-a:order:v1" {
		t.Fatalf("scope 不符: %q %v", got, err)
	}
	if got2, _ := tenant.Scope("tenant-a", "order", "v1"); got2 != got {
		t.Fatal("scope 应确定性")
	}
	for _, tc := range []struct {
		id    tenant.ID
		parts []string
	}{
		{"", nil},
		{"tenant-a", []string{""}},
		{"tenant-a", []string{"bad:part"}},
		{"tenant-a", []string{"bad part"}},
		{"tenant-a", []string{strings.Repeat("x", 120)}},
	} {
		if _, err := tenant.Scope(tc.id, tc.parts...); codeOf(err) != "invalid_argument" {
			t.Fatalf("非法 scope(%q,%v) 应 invalid: %v", tc.id, tc.parts, err)
		}
	}
	key, err := tenant.UniqueKey("tenant-a", "order-1")
	if err != nil || key != "tenant-a:order-1" {
		t.Fatalf("UniqueKey: %q %v", key, err)
	}
	if _, err := tenant.UniqueKey("tenant-a", ""); codeOf(err) != "invalid_argument" {
		t.Fatalf("空 key 应 invalid: %v", err)
	}
	if _, err := tenant.UniqueKey("bad id", "k"); codeOf(err) != "invalid_argument" {
		t.Fatalf("非法租户应 invalid: %v", err)
	}
}
