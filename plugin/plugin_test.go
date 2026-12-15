package plugin_test

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/plugin"
)

func codeOf(err error) string {
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// TestRegisterOrderAndDeps 顺序保持 + Logger 默认注入。
func TestRegisterOrderAndDeps(t *testing.T) {
	app := risego.New()
	var calls []string
	var logger *slog.Logger

	p1 := plugin.Func("a", "v1.0.0", func(_ *risego.App, _ plugin.Deps) error {
		calls = append(calls, "a")
		return nil
	})
	p2 := plugin.Func("b", "v1.0.0", func(_ *risego.App, deps plugin.Deps) error {
		calls = append(calls, "b")
		logger = deps.Logger
		return nil
	})
	if err := plugin.Register(app, plugin.Deps{}, p1, p2); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(calls) != 2 || calls[0] != "a" || calls[1] != "b" {
		t.Fatalf("注册顺序不符: %v", calls)
	}
	if logger == nil {
		t.Fatal("Deps.Logger 为 nil 时应注入 slog.Default")
	}
}

// TestRegisterDuplicateName 重复 Name 在注册期报 invalid_argument。
func TestRegisterDuplicateName(t *testing.T) {
	app := risego.New()
	p := plugin.Func("dup", "v1", func(*risego.App, plugin.Deps) error { return nil })
	err := plugin.Register(app, plugin.Deps{}, p, p)
	if codeOf(err) != "invalid_argument" {
		t.Fatalf("重复注册错误码=%q err=%v", codeOf(err), err)
	}
}

// TestRegisterInvalidInputs nil app / nil 插件 / 空 Name / 空注册函数。
func TestRegisterInvalidInputs(t *testing.T) {
	p := plugin.Func("ok", "v1", func(*risego.App, plugin.Deps) error { return nil })
	if err := plugin.Register(nil, plugin.Deps{}, p); codeOf(err) != "invalid_argument" {
		t.Fatalf("nil app 应 invalid_argument: %v", err)
	}
	if err := plugin.Register(risego.New(), plugin.Deps{}, nil); codeOf(err) != "invalid_argument" {
		t.Fatalf("nil 插件应 invalid_argument: %v", err)
	}
	if err := plugin.Register(risego.New(), plugin.Deps{}, plugin.Func("", "v1", nil)); codeOf(err) != "invalid_argument" {
		t.Fatalf("空 Name 应 invalid_argument: %v", err)
	}
	if err := plugin.Register(risego.New(), plugin.Deps{}, plugin.Func("x", "v1", nil)); codeOf(err) != "invalid_argument" {
		t.Fatalf("空注册函数应 invalid_argument: %v", err)
	}
}

// TestRegisterStopsOnFailure 注册失败即中止，后续插件不执行；
// 错误码 internal_error（保留 cause 上下文）。
func TestRegisterStopsOnFailure(t *testing.T) {
	app := risego.New()
	boom := errors.New("boom")
	called := false
	failing := plugin.Func("bad", "v1", func(*risego.App, plugin.Deps) error { return boom })
	after := plugin.Func("after", "v1", func(*risego.App, plugin.Deps) error {
		called = true
		return nil
	})
	err := plugin.Register(app, plugin.Deps{}, failing, after)
	if codeOf(err) != "internal_error" {
		t.Fatalf("失败错误码=%q err=%v", codeOf(err), err)
	}
	if !errors.Is(err, boom) {
		t.Fatalf("错误应保留 cause: %v", err)
	}
	if called {
		t.Fatal("注册失败后不应继续执行后续插件")
	}
}

// v1.7.0（ADR-025）：同一 App 只能调用一次 Register（单次调用契约）。
func TestRegisterSingleCallPerApp(t *testing.T) {
	app := risego.New()
	p1 := plugin.Func("a", "v1", func(*risego.App, plugin.Deps) error { return nil })
	if err := plugin.Register(app, plugin.Deps{}, p1); err != nil {
		t.Fatalf("首次 Register 应成功: %v", err)
	}
	p2 := plugin.Func("b", "v1", func(*risego.App, plugin.Deps) error { return nil })
	if err := plugin.Register(app, plugin.Deps{}, p2); codeOf(err) != "invalid_argument" {
		t.Fatalf("同一 App 第二次 Register 应 invalid_argument: %v", err)
	}
	// 新 App 不受影响
	if err := plugin.Register(risego.New(), plugin.Deps{}, p2); err != nil {
		t.Fatalf("新 App 应可注册: %v", err)
	}
}
