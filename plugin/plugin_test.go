package plugin_test

import (
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/plugin"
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

// ADR-047：依赖排序/插件回调失败仍占用 App（失败后该 App 必须丢弃）。
func TestRegisterFailureStillClaimsApp(t *testing.T) {
	app := risego.New()
	bad := plugin.Func("bad", "v1", func(*risego.App, plugin.Deps) error { return errors.New("boom") })
	if err := plugin.Register(app, plugin.Deps{}, bad); err == nil {
		t.Fatal("插件回调失败应返回错误")
	}
	if err := plugin.Register(app, plugin.Deps{}, plugin.Func("ok", "v1", func(*risego.App, plugin.Deps) error { return nil })); codeOf(err) != "invalid_argument" {
		t.Fatalf("失败后同 App 再次 Register 应 invalid_argument: %v", err)
	}
	// 依赖排序失败同样占用
	app2 := risego.New()
	missingDeps := depPlugin{name: "needs2", deps: []string{"absent"}}
	if err := plugin.Register(app2, plugin.Deps{}, missingDeps); err == nil {
		t.Fatal("缺失依赖应报错")
	}
	if err := plugin.Register(app2, plugin.Deps{}, plugin.Func("ok", "v1", func(*risego.App, plugin.Deps) error { return nil })); codeOf(err) != "invalid_argument" {
		t.Fatalf("依赖失败后同 App 应仍被占用: %v", err)
	}
}

// ADR-047：入参校验失败不占用 App，修正后同 App 可成功注册。
func TestRegisterInvalidInputDoesNotClaim(t *testing.T) {
	app := risego.New()
	if err := plugin.Register(app, plugin.Deps{}, nil); codeOf(err) != "invalid_argument" {
		t.Fatalf("nil 插件应 invalid_argument: %v", err)
	}
	if err := plugin.Register(app, plugin.Deps{}, plugin.Func("ok", "v1", func(*risego.App, plugin.Deps) error { return nil })); err != nil {
		t.Fatalf("入参错误后应仍可注册: %v", err)
	}
}

// ADR-047：并发对同一 App 调用 Register 仅一个成功。
func TestRegisterConcurrentSingleWinner(t *testing.T) {
	app := risego.New()
	const n = 8
	var wg sync.WaitGroup
	var ok, invalid int32
	p := plugin.Func("one", "v1", func(*risego.App, plugin.Deps) error { return nil })
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := plugin.Register(app, plugin.Deps{}, p); err == nil {
				atomic.AddInt32(&ok, 1)
			} else if codeOf(err) == "invalid_argument" {
				atomic.AddInt32(&invalid, 1)
			} else {
				t.Errorf("意外错误: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || invalid != n-1 {
		t.Fatalf("并发注册应恰好一个成功: ok=%d invalid=%d", ok, invalid)
	}
}

// nil App ClaimPluginRegistration 安全返回 false。
func TestClaimPluginRegistrationNilAndOnce(t *testing.T) {
	var nilApp *risego.App
	if nilApp.ClaimPluginRegistration() {
		t.Fatal("nil App 应返回 false")
	}
	app := risego.New()
	if !app.ClaimPluginRegistration() || app.ClaimPluginRegistration() {
		t.Fatal("首次 true、后续 false")
	}
}
