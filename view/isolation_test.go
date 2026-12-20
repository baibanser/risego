package view_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"text/template"
	"time"

	"github.com/baibanser/risego/v2/view"
)

// VIEW-04：多个独立 Manager 的配置、函数集、Globals 与热更新互不污染。
func TestMultiManagerIsolation(t *testing.T) {
	cfgA := view.Default()
	cfgA.FS = fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte(`{{ upper .Name }}|{{ .Global }}`)}}
	cfgA.Funcs = template.FuncMap{"upper": strings.ToUpper}
	cfgA.Globals = map[string]any{"Global": "A"}
	mgrA, err := view.New(cfgA)
	if err != nil {
		t.Fatalf("New A: %v", err)
	}

	cfgB := view.Default()
	cfgB.FS = fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte(`{{ .Name }}|{{ .Global }}`)}}
	cfgB.Globals = map[string]any{"Global": "<b>B</b>"}
	mgrB, err := view.New(cfgB)
	if err != nil {
		t.Fatalf("New B: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for i := 0; i < 16; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			out, err := render(mgrA, "index", map[string]any{"Name": "x"})
			if err != nil || out != "X|A" {
				errs <- "A: " + out + " err=" + errText(err)
			}
		}()
		go func() {
			defer wg.Done()
			out, err := render(mgrB, "index", map[string]any{"Name": "<script>alert(1)</script>"})
			want := "&lt;script&gt;alert(1)&lt;/script&gt;|&lt;b&gt;B&lt;/b&gt;"
			if err != nil || out != want {
				errs <- "B: " + out + " err=" + errText(err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}

	// A 注册的函数不会泄漏到 B：B 引用 upper 在编译期即失败。
	cfgB2 := cfgB
	cfgB2.FS = fstest.MapFS{"upper.html": &fstest.MapFile{Data: []byte(`{{ upper .Name }}`)}}
	if _, err := view.New(cfgB2); err == nil {
		t.Fatal("函数集不应跨 Manager 泄漏")
	}
}

func errText(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

// 一个 Manager 的 DevReload 变化不影响另一个独立 Manager。
func TestMultiManagerReloadIsolation(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir1, "p.html"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "p.html"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg1 := view.Default()
	cfg1.Directory = dir1
	cfg1.DevReload = true
	m1, err := view.New(cfg1)
	if err != nil {
		t.Fatal(err)
	}
	cfg2 := view.Default()
	cfg2.Directory = dir2
	cfg2.DevReload = true
	m2, err := view.New(cfg2)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := render(m1, "p", nil); err != nil || out != "one" {
		t.Fatalf("m1 初始: %q %v", out, err)
	}
	if out, err := render(m2, "p", nil); err != nil || out != "two" {
		t.Fatalf("m2 初始: %q %v", out, err)
	}

	// 修改 dir2 并推进 mtime 触发 m2 重建；m1 必须保持旧内容。
	if err := os.WriteFile(filepath.Join(dir2, "p.html"), []byte("two-updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(filepath.Join(dir2, "p.html"), future, future); err != nil {
		t.Fatal(err)
	}
	// P-15 内部节流：轮询等待 m2 在节流窗口后重载
	deadline := time.Now().Add(2 * time.Second)
	var out2 string
	var err2 error
	for time.Now().Before(deadline) {
		out2, err2 = render(m2, "p", nil)
		if err2 == nil && out2 == "two-updated" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err2 != nil || out2 != "two-updated" {
		t.Fatalf("m2 重建: %q %v", out2, err2)
	}
	if out, err := render(m1, "p", nil); err != nil || out != "one" {
		t.Fatalf("m1 不应受 m2 热更新影响: %q %v", out, err)
	}
}
