package view_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view"
)

func TestFiltersBasicAndChain(t *testing.T) {
	files := map[string]string{
		"a.html": `{$name|trim|upper}|{$lower|lower}|{$num|number_format="2"}|` +
			`{$small|number_format}|{$list|length}|{$zh|length}|{$m|length}|` +
			`{$t|date="Y-m-d H:i:s"}|{$nilv|length}|{$missing|default="x"|upper}`,
	}
	data := map[string]any{
		"name":  "  Tom  ",
		"lower": "ABC",
		"num":   1234567.891,
		"small": 1234.5,
		"list":  []int{1, 2, 3},
		"zh":    "中文",
		"m":     map[string]int{"a": 1, "b": 2},
		"t":     time.Date(2026, 12, 15, 9, 5, 7, 0, time.UTC),
		"nilv":  nil,
	}
	out := mustRender(t, files, "a", data)
	want := `TOM|abc|1,234,567.89|1,235|3|2|2|2026-12-15 09:05:07|0|X`
	if out != want {
		t.Fatalf("输出 = %q，期望 %q", out, want)
	}
}

func TestFilterJSONEscaped(t *testing.T) {
	files := map[string]string{"a.html": `{$obj|json}`}
	out := mustRender(t, files, "a", map[string]any{
		"obj": map[string]any{"a": "<b>"},
	})
	if strings.Contains(out, "<b>") {
		t.Fatalf("json 输出必须经过 HTML 转义: %q", out)
	}
	if !strings.Contains(out, `\u003cb\u003e`) || !strings.Contains(out, "&#34;a&#34;") {
		t.Fatalf("json 转义输出不符合预期: %q", out)
	}
}

func TestFilterTypeErrors(t *testing.T) {
	cases := []struct {
		name string
		src  string
		data map[string]any
	}{
		{"upper 非字符串", `{$n|upper}`, map[string]any{"n": 1}},
		{"length 不支持类型", `{$n|length}`, map[string]any{"n": 123}},
		{"date 非时间", `{$s|date="Y-m-d"}`, map[string]any{"s": "2026-01-01"}},
		{"number_format 非数值", `{$s|number_format}`, map[string]any{"s": "abc"}},
		{"json 不可序列化", `{$ch|json}`, map[string]any{"ch": func() {}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := renderSrc(t, map[string]string{"a.html": tc.src}, "a", tc.data, nil)
			if err == nil || codeOf(t, err) != view.CodeFilterType {
				t.Fatalf("期望 %s，得到 %v", view.CodeFilterType, err)
			}
			var ee *errs.Error
			if errors.As(err, &ee) && len(ee.Meta) != 0 {
				t.Fatalf("Meta 应为空: %v", ee.Meta)
			}
		})
	}
}

func TestFilterCompileErrors(t *testing.T) {
	cases := []string{
		`{$x|upper="arg"}`,
		`{$x|date}`,
		`{$x|date="y-m-d"}`,
		`{$x|date=""}`,
		`{$x|number_format="abc"}`,
		`{$x|number_format="11"}`,
		`{$x|raw}`,
	}
	for _, src := range cases {
		_, err := renderSrc(t, map[string]string{"a.html": src}, "a", map[string]any{"x": "ok"}, nil)
		if err == nil || codeOf(t, err) != view.CodeParseFailed {
			t.Fatalf("%q 期望 %s，得到 %v", src, view.CodeParseFailed, err)
		}
	}
}

func TestFilterDateAcceptsPointerAndNil(t *testing.T) {
	files := map[string]string{"a.html": `{$t|date="Y/m/d"}|{$p|date="H:i"}|{$nilv|date="Y"}`}
	tm := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	out := mustRender(t, files, "a", map[string]any{"t": tm, "p": &tm, "nilv": nil})
	if out != "2026/01/02|03:04|" {
		t.Fatalf("输出 = %q", out)
	}
}
