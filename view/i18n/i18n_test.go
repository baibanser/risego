package i18n_test

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/lang"
	"github.com/baibanser/risego/v2/view"
	viewi18n "github.com/baibanser/risego/v2/view/i18n"
)

func TestFuncsWithMapTranslatorAndEscaping(t *testing.T) {
	tr := lang.MapTranslator{
		Default: "zh_CN",
		Messages: map[string]map[string]string{
			"zh_CN": {"greeting": "你好", "unsafe": `<b>not html</b>`},
			"en_US": {"greeting": "Hello"},
		},
	}
	fsys := fstest.MapFS{
		"index.html": {Data: []byte(`<p>{{ t .locale "greeting" "默认" }}|{{ t .locale "missing" "fallback" }}|{{ t .locale "unsafe" "x" }}</p>`)},
	}
	cfg := view.Default()
	cfg.FS = fsys
	cfg.Funcs = viewi18n.Funcs(tr)
	m, err := view.New(cfg)
	if err != nil {
		t.Fatalf("view.New: %v", err)
	}
	var out bytes.Buffer
	if err := m.Render(&out, "index", map[string]any{"locale": "zh-CN"}); err != nil {
		t.Fatalf("Render zh: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, `<p>你好|fallback|&lt;b&gt;not html&lt;/b&gt;</p>`) {
		t.Fatalf("中文/回退/转义结果错误: %s", got)
	}
	out.Reset()
	if err := m.Render(&out, "index", map[string]any{"locale": "en-US"}); err != nil {
		t.Fatalf("Render en: %v", err)
	}
	if !strings.Contains(out.String(), `<p>Hello|`) {
		t.Fatalf("英文 locale 结果错误: %s", out.String())
	}
	// 空 locale 使用默认 locale。
	out.Reset()
	if err := m.Render(&out, "index", map[string]any{}); err != nil {
		t.Fatalf("Render default: %v", err)
	}
	if !strings.Contains(out.String(), `<p>你好|`) {
		t.Fatalf("默认 locale 结果错误: %s", out.String())
	}
}

func TestFuncsNilTranslatorAndDefaultLocale(t *testing.T) {
	funcs := viewi18n.Funcs(nil, "en_US")
	fn, ok := funcs["t"].(func(locale any, code, fallback string) string)
	if !ok {
		t.Fatalf("Funcs 应注册 t 函数: %#v", funcs)
	}
	if got := fn("", "k", "fallback"); got != "fallback" {
		t.Fatalf("nil translator 应返回 fallback: %q", got)
	}
	if got := fn("zh-CN", "k", "fallback <x>"); got != "fallback <x>" {
		t.Fatalf("fallback 原样返回（由模板转义）: %q", got)
	}
}

func TestFuncsConcurrentRender(t *testing.T) {
	tr := lang.MapTranslator{
		Default: "en_US",
		Messages: map[string]map[string]string{
			"en_US": {"k": "EN"},
			"zh_CN": {"k": "ZH"},
		},
	}
	fsys := fstest.MapFS{"a.html": {Data: []byte(`{{ t .locale "k" "fb" }}`)}}
	cfg := view.Default()
	cfg.FS = fsys
	cfg.Funcs = viewi18n.Funcs(tr)
	m, err := view.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			loc := "en_US"
			want := "EN"
			if i%2 == 0 {
				loc = "zh_CN"
				want = "ZH"
			}
			var b bytes.Buffer
			if err := m.Render(&b, "a", map[string]any{"locale": loc}); err != nil {
				t.Errorf("Render: %v", err)
				return
			}
			if b.String() != want {
				t.Errorf("locale=%s got %q want %q", loc, b.String(), want)
			}
		}(i)
	}
	wg.Wait()
}
