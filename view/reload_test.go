package view_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/view"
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
	if out, err := render(m, "index/index", nil); err != nil || out != "v2" {
		t.Fatalf("重载后渲染 = %q, %v", out, err)
	}

	// 新增文件也应被检测到
	writeTemplate(t, dir, "index/new.html", "n")
	if out, err := render(m, "index/new", nil); err != nil || out != "n" {
		t.Fatalf("新增模板渲染 = %q, %v", out, err)
	}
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
