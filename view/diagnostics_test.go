package view_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/view"
)

func TestLocationExtractsTemplateError(t *testing.T) {
	cfg := view.Default()
	cfg.FS = fstestMap(map[string]string{
		"index/index.html": "line1\n{if condition=\"$x >\"}x{/if}\n",
	})
	_, err := view.New(cfg)
	if err == nil {
		t.Fatal("期望编译错误")
	}
	loc, ok := view.Location(err)
	if !ok {
		t.Fatal("Location 应命中模板错误")
	}
	if loc.File != "index/index.html" || loc.Line != 2 || loc.Col <= 0 {
		t.Fatalf("定位不符: %+v", loc)
	}
	if !strings.Contains(loc.Snippet, "condition") {
		t.Fatalf("缺少源码片段: %q", loc.Snippet)
	}
	if _, ok := view.Location(errors.New("plain")); ok {
		t.Fatal("普通错误不应命中")
	}
	if _, ok := view.Location(nil); ok {
		t.Fatal("nil 不应命中")
	}
}
