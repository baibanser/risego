package plugin

import (
	"runtime"
	"testing"
	"time"
	"weak"

	"github.com/baibanser/risego/v2"
)

// ADR-047：移除 pluginApps 弱表后，注册状态内聚到 App，App 不再被包级表持有，可正常被回收。
func TestRegisteredAppCollectable(t *testing.T) {
	wp := registerForCleanup(t)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if wp.Value() == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("App 在注册后仍未被 GC 回收（疑似存在包级引用残留）")
}

// registerForCleanup 在独立函数中创建并注册 App，返回其弱指针使 App 在返回后可被回收。
func registerForCleanup(t *testing.T) weak.Pointer[risego.App] {
	t.Helper()
	app := risego.New()
	wp := weak.Make(app)
	if err := Register(app, Deps{}, Func("cleanup", "v1", func(*risego.App, Deps) error { return nil })); err != nil {
		t.Fatalf("Register: %v", err)
	}
	return wp
}
