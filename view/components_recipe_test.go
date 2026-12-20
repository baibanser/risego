package view_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/view"
)

// ADR-052：组件最小兼容方案 = include 可复用片段 + extend/block 布局槽位，继续保持自动转义。
func TestComponentsRecipeIncludeAndBlocks(t *testing.T) {
	fsys := fstest.MapFS{
		"layout/base.html":      {Data: []byte(`<title>{block name="title"}默认{/block}</title><main>{block name="content"}默认内容{/block}</main>`)},
		"components/alert.html": {Data: []byte(`<div class="alert alert-{$alert.level}">{$alert.message}</div>`)},
		"order/index.html":      {Data: []byte(`{extend name="layout/base" /}{block name="title"}订单{/block}{block name="content"}{include file="components/alert" /}{/block}`)},
	}
	cfg := view.Default()
	cfg.FS = fsys
	m, err := view.New(cfg)
	if err != nil {
		t.Fatalf("view.New: %v (cause=%v)", err, errors.Unwrap(err))
	}
	var out bytes.Buffer
	data := map[string]any{"alert": map[string]string{"level": "warn", "message": `<b>库存不足</b>`}}
	if err := m.Render(&out, "order/index", data); err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, `<title>订单</title>`) ||
		!strings.Contains(got, `<div class="alert alert-warn">&lt;b&gt;库存不足&lt;/b&gt;</div>`) {
		t.Fatalf("组件 include/block 渲染或转义错误: %s", got)
	}
	if strings.Contains(got, `<b>库存不足</b>`) {
		t.Fatalf("组件数据不得绕过 html/template 转义: %s", got)
	}
}
