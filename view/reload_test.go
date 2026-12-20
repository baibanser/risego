package view_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/view"
)

func writeTemplate(t *testing.T, root, name, body string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	// 原子替换：DevReload 并发读取期间不允许看到截断中的半成品（空文件）。
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		t.Fatal(err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.WriteString(body); err != nil {
		_ = tmp.Close()
		t.Fatal(err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		t.Fatal(err)
	}
	if err := tmp.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpName, p); err != nil {
		t.Fatal(err)
	}
	return p
}

// touch 把 mtime 推到未来，避免同一时间戳精度导致 DevReload 检测不到变化。
func touch(t *testing.T, p string) {
	t.Helper()
	ts := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(p, ts, ts); err != nil {
		t.Fatal(err)
	}
}

// waitRender 在 DevReload 内部节流窗口后轮询渲染，直到得到期望输出或超时。
func waitRender(t *testing.T, m *view.Manager, name, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var lastOut string
	var lastErr error
	for time.Now().Before(deadline) {
		out, err := render(m, name, nil)
		if err == nil && out == want {
			return
		}
		lastOut, lastErr = out, err
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待重载输出 %q 超时: last=%q err=%v", want, lastOut, lastErr)
}

func TestDevReloadPicksUpChanges(t *testing.T) {
	dir := t.TempDir()
	p := writeTemplate(t, dir, "index/index.html", "v1")
	m, err := view.New(view.Config{Directory: dir, DevReload: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if out, err := render(m, "index/index", nil); err != nil || out != "v1" {
		t.Fatalf("首次渲染 = %q, %v", out, err)
	}

	writeTemplate(t, dir, "index/index.html", "v2")
	touch(t, p)
	waitRender(t, m, "index/index", "v2")

	// 新增文件也应被检测到
	writeTemplate(t, dir, "index/new.html", "n")
	waitRender(t, m, "index/new", "n")
}

// 回归 P-15：DevReload 内部节流窗口内不重复全量扫描（改动延迟到窗口后可见）。
func TestDevReloadThrottledInternally(t *testing.T) {
	dir := t.TempDir()
	p := writeTemplate(t, dir, "a.html", "v1")
	m, err := view.New(view.Config{Directory: dir, DevReload: true})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := render(m, "a", nil); err != nil || out != "v1" {
		t.Fatalf("首次渲染 = %q, %v", out, err)
	}
	writeTemplate(t, dir, "a.html", "v2")
	touch(t, p)
	// 节流窗口内立即渲染仍返回旧版本（不触发 FS 遍历）
	if out, err := render(m, "a", nil); err != nil || out != "v1" {
		t.Fatalf("节流窗口内应继续使用旧模板: %q, %v", out, err)
	}
	// 窗口后可见新版本
	waitRender(t, m, "a", "v2")
}

func TestDevReloadKeepsLastGoodTreeOnError(t *testing.T) {
	dir := t.TempDir()
	p := writeTemplate(t, dir, "a.html", "ok")
	m, err := view.New(view.Config{Directory: dir, DevReload: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	writeTemplate(t, dir, "a.html", "{{ .x")
	touch(t, p)
	out, err := render(m, "a", nil)
	if err != nil {
		t.Fatalf("编译失败不应影响线上渲染: %v", err)
	}
	if out != "ok" {
		t.Fatalf("应继续使用旧版本，得到 %q", out)
	}
}

func TestDevReloadConcurrentRender(t *testing.T) {
	dir := t.TempDir()
	p := writeTemplate(t, dir, "a.html", "v1")
	m, err := view.New(view.Config{Directory: dir, DevReload: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				out, err := render(m, "a", nil)
				if err != nil {
					t.Errorf("并发渲染失败: %v", err)
					return
				}
				if out != "v1" && out != "v2" {
					t.Errorf("并发渲染得到意外内容: %q", out)
					return
				}
			}
		}()
	}
	for k := 0; k < 5; k++ {
		if k%2 == 0 {
			writeTemplate(t, dir, "a.html", "v2")
		} else {
			writeTemplate(t, dir, "a.html", "v1")
		}
		touch(t, p)
	}
	wg.Wait()
}
