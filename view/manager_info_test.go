package view_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/view"
)

func fstestMap(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

func renderVar(m *view.Manager, name string, data any) (string, error) {
	var sb strings.Builder
	err := m.Render(&sb, name, data)
	return sb.String(), err
}

func TestManagerTemplatesAndCompiled(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index/index.html", `{include file="partials/header" /}<h1>{$title}</h1>`)
	write("partials/header.html", `<header>{$title}</header>`)

	m, err := view.New(view.Config{Directory: dir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	infos := m.Templates()
	if len(infos) != 2 {
		t.Fatalf("模板数量 = %d: %+v", len(infos), infos)
	}
	if infos[0].Name != "index/index" || infos[1].Name != "partials/header" {
		t.Fatalf("排序/名称不符: %+v", infos)
	}
	if infos[0].Alias != "index/index.html" || infos[0].File != "index/index.html" {
		t.Fatalf("别名/文件不符: %+v", infos[0])
	}
	if len(infos[0].Dependencies) != 1 || infos[0].Dependencies[0] != "partials/header.html" {
		t.Fatalf("依赖不符: %+v", infos[0].Dependencies)
	}
	// 返回副本：修改不应影响 Manager
	infos[0].Dependencies[0] = "mutated"
	if got := m.Templates()[0].Dependencies[0]; got != "partials/header.html" {
		t.Fatalf("Templates 未返回副本: %q", got)
	}
	src, ok := m.Compiled("index/index")
	if !ok || !strings.Contains(src, "__rgValue") {
		t.Fatalf("Compiled 未返回编译产物: ok=%v src=%q", ok, src)
	}
	if _, ok := m.Compiled("nope"); ok {
		t.Fatal("未知模板不应返回产物")
	}
	if err := m.Check(); err != nil {
		t.Fatalf("Check 合法模板应通过: %v", err)
	}

	// 破坏文件后 Check 应失败，且不替换当前集合
	write("index/index.html", `{include file="nope" /}`)
	if err := m.Check(); err == nil {
		t.Fatal("Check 应检出坏模板")
	} else if codeOf(t, err) != view.CodeNotFound {
		t.Fatalf("期望 %s，得到 %v", view.CodeNotFound, err)
	}
	out, err := renderVar(m, "index/index", map[string]any{"title": "T"})
	if err != nil || out != `<header>T</header><h1>T</h1>` {
		t.Fatalf("Check 失败不应影响已发布集合: %q, %v", out, err)
	}
}
