package view_test

import (
	"testing"

	"github.com/baibanser/risego/v2/view"
)

type embeddedBase struct{ Name string }
type embeddedOuter struct{ *embeddedBase }
type embeddedTagged struct {
	*embeddedBase `db:"base"`
}

// 回归 B-09：模板访问 nil 嵌入指针的提升字段不得 panic。
func TestStructNilEmbeddedPointerNoPanic(t *testing.T) {
	files := map[string]string{"a.html": `{{ .Name }}`}

	// 非 nil 嵌入指针正常输出
	out, err := renderSrc(t, files, "a", embeddedOuter{embeddedBase: &embeddedBase{Name: "ok"}}, nil)
	if err != nil || out != "ok" {
		t.Fatalf("非 nil 嵌入指针输出 = %q, %v", out, err)
	}

	// 无 Globals + nil 嵌入指针：不 panic，按字段缺失走渲染错误（沿用既有错误语义）
	_, err = renderSrc(t, files, "a", embeddedOuter{}, nil)
	if err == nil || codeOf(t, err) != view.CodeRenderFailed {
		t.Fatalf("nil 嵌入指针应返回 %s，得到 %v", view.CodeRenderFailed, err)
	}

	// 小写字段路径同样安全
	_, err = renderSrc(t, map[string]string{"a.html": `{$o.name}`}, "a",
		map[string]any{"o": embeddedOuter{}}, nil)
	if err == nil || codeOf(t, err) != view.CodeRenderFailed {
		t.Fatalf("小写路径 nil 嵌入指针应返回 %s，得到 %v", view.CodeRenderFailed, err)
	}

	// 启用 Globals（struct 先经 mergeData）：不 panic，按宽松缺失键输出空
	out, err = renderSrc(t, files, "a", embeddedOuter{}, func(c *view.Config) {
		c.Globals = map[string]any{"site": "S"}
	})
	if err != nil {
		t.Fatalf("Globals 下 nil 嵌入指针不应报错: %v", err)
	}
	if out != "" {
		t.Fatalf("Globals 下 nil 嵌入指针输出 = %q，期望空", out)
	}

	// 带 tag 的嵌入指针同样不 panic
	_, err = renderSrc(t, map[string]string{"a.html": `{{ .Name }}`}, "a", embeddedTagged{}, nil)
	if err == nil || codeOf(t, err) != view.CodeRenderFailed {
		t.Fatalf("tag 嵌入指针应返回 %s，得到 %v", view.CodeRenderFailed, err)
	}
}
