package plugin

import (
	"runtime"
	"testing"
	"time"
	"weak"

	"github.com/baibanser/risego"
)

// v1.7.1（ADR-026）：pluginApps 使用 weak.Pointer 键并在 App 回收后由清理回调删除表项。
func TestPluginRegistrationStateReleasedWithApp(t *testing.T) {
	wp := registerForCleanup(t)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		pluginAppMu.Lock()
		_, used := pluginApps[wp]
		pluginAppMu.Unlock()
		if !used {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("App 回收后 pluginApps 表项未清理（弱引用/清理失效）")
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
