package view_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view"
)

func TestL2Switch(t *testing.T) {
	files := map[string]string{
		"a.html": `{switch name="status"}` +
			`{case value="1"}one` +
			`{case value="1|3"}one-three` +
			`{case value="$other"}other` +
			`{default /}none{/switch}`,
	}
	cases := []struct {
		data map[string]any
		want string
	}{
		{map[string]any{"status": 1, "other": 1}, "one"},
		{map[string]any{"status": 3}, "one-three"},
		{map[string]any{"status": 2, "other": 2}, "other"},
		{map[string]any{"status": 9}, "none"},
		{map[string]any{"status": "3"}, "one-three"},
	}
	for _, tc := range cases {
		out := mustRender(t, files, "a", tc.data)
		if out != tc.want {
			t.Fatalf("switch data=%v 输出=%q want=%q", tc.data, out, tc.want)
		}
	}
}

func TestL2SwitchNestedAndIsolation(t *testing.T) {
	files := map[string]string{
		"a.html": `{switch name="outer"}{case value="1"}{switch name="inner"}{case value="x"}X{default /}Y{/switch}{case value="2"}two{default /}other{/switch}{$outer}-{$inner}`,
	}
	out := mustRender(t, files, "a", map[string]any{"outer": 1, "inner": "x"})
	if out != "X1-x" {
		t.Fatalf("嵌套 switch 输出=%q", out)
	}
}

func TestL2CompareAndRange(t *testing.T) {
	files := map[string]string{
		"a.html": `{compare name="n" value="5"}eq{/compare}|` +
			`{compare name="n" value="4" type="neq"}neq{/compare}|` +
			`{compare name="n" value="4" type="gt"}gt{/compare}|` +
			`{compare name="n" value="5" type="egt"}egt{/compare}|` +
			`{compare name="n" value="6" type="lt"}lt{/compare}|` +
			`{compare name="n" value="5" type="elt"}elt{/compare}|` +
			`{compare name="s" value="b" type="equal"}equal{/compare}|` +
			`{compare name="s" value="$other" type="notequal"}notequal{/compare}|` +
			`{compare name="n" value="$other" type="eq"}vareq{/compare}`,
	}
	out := mustRender(t, files, "a", map[string]any{"n": 5, "s": "b", "other": 5})
	if out != "eq|neq|gt|egt|lt|elt|equal|notequal|vareq" {
		t.Fatalf("compare 输出=%q", out)
	}

	files = map[string]string{
		"a.html": `{range name="id" value="1,2,3" type="in"}in{/range}|` +
			`{range name="id" value="$allowed" type="notin"}notin{/range}|` +
			`{range name="n" value="10,20" type="between"}between{/range}|` +
			`{range name="n" value="10,20" type="notbetween"}notbetween{/range}|` +
			`{in name="id" value="1,2,3"}sugar-in{/in}|` +
			`{notin name="id" value="4,5"}sugar-notin{/notin}|` +
			`{between name="n" value="10,20"}sugar-between{/between}|` +
			`{notbetween name="n" value="30,40"}sugar-notbetween{/notbetween}`,
	}
	out = mustRender(t, files, "a", map[string]any{"id": 2, "n": 15, "allowed": []int{3, 4}})
	if out != "in|notin|between||sugar-in|sugar-notin|sugar-between|sugar-notbetween" {
		t.Fatalf("range 输出=%q", out)
	}
}

func TestL2VolistAttributes(t *testing.T) {
	files := map[string]string{
		"a.html": `{volist name="items" id="it" key="k" offset="1" length="2" mod="2"}{$k}:{$it}:{$mod};{/volist}|` +
			`{volist name="items" id="it" offset="10" empty="none"}{$it}{/volist}|` +
			`{volist name="none" id="it" empty="empty"}{$it}{/volist}|` +
			`{volist name="items" id="it" length="0" empty="zero"}{$it}{/volist}|` +
			`{volist name="m" id="v" key="k" offset="1" length="1" mod="2"}{$k}={$v}:{$mod};{/volist}|` +
			`{volist name="m" id="v" key="k"}{$k}={$v};{/volist}|` +
			`{$mod}`,
	}
	out := mustRender(t, files, "a", map[string]any{
		"items": []string{"a", "b", "c", "d"},
		"none":  nil,
		"m":     map[string]int{"c": 3, "a": 1, "b": 2},
		"mod":   9,
	})
	want := `1:b:0;2:c:1;|none|empty|zero|b=2:0;|a=1;b=2;c=3;|9`
	if out != want {
		t.Fatalf("volist 输出=%q\nwant=%q", out, want)
	}
}

func TestL2VolistEmptyLiteralAndNested(t *testing.T) {
	files := map[string]string{
		"a.html": `{volist name="items" id="row" empty="<em>none</em>"}{switch name="row.kind"}{case value="a"}A{case value="b"}B{default /}?{/switch}{/volist}`,
	}
	out := mustRender(t, files, "a", map[string]any{"items": []map[string]any{{"kind": "a"}, {"kind": "b"}}})
	if out != "AB" {
		t.Fatalf("嵌套 volist/switch 输出=%q", out)
	}
	out = mustRender(t, files, "a", map[string]any{"items": []any{}})
	if out != "<em>none</em>" {
		t.Fatalf("empty 字面量输出=%q", out)
	}
}

func TestL2IncludeVarValue(t *testing.T) {
	files := map[string]string{
		"partials/header.html": `<h1>{$title}</h1><span>{$raw}</span><i>{$badge}</i><b>{$nested}</b>`,
		"partials/nested.html": `{include file="partials/title" var="title" value="Inner" /}{$title}`,
		"partials/title.html":  `{$title}`,
		"a.html": `{include file="partials/header" var="title" value="$page_title" /}|` +
			`{include file="partials/header" var="title" value="Lit" /}|` +
			`{include file="partials/nested" var="badge" value="ok" /}|{$title}:{$badge}:{$nested}|` +
			`{volist name="rows" id="row"}{include file="partials/title" var="title" value="$row.name" /};{/volist}`,
	}
	out := mustRender(t, files, "a", map[string]any{
		"page_title": `<b>Hi</b>`,
		"raw":        `<script>alert(1)</script>`,
		"title":      "Root",
		"badge":      "rootbadge",
		"nested":     "rootnested",
		"rows":       []map[string]any{{"name": "Ann"}, {"name": "Bob"}},
	})
	want := `<h1>&lt;b&gt;Hi&lt;/b&gt;</h1><span>&lt;script&gt;alert(1)&lt;/script&gt;</span>` +
		`<i>rootbadge</i><b>rootnested</b>|<h1>Lit</h1><span>&lt;script&gt;alert(1)&lt;/script&gt;</span><i>rootbadge</i><b>rootnested</b>|` +
		`InnerRoot|Root:rootbadge:rootnested|Ann;Bob;`
	if out != want {
		t.Fatalf("include var/value 输出=%q\nwant=%q", out, want)
	}
}

func TestL2Errors(t *testing.T) {
	cases := []struct {
		name string
		src  string
		code string
	}{
		{"case outside switch", `{case value="1"}x`, view.CodeParseFailed},
		{"default outside switch", `{default /}`, view.CodeParseFailed},
		{"switch no branch", `{switch name="x"}{/switch}`, view.CodeParseFailed},
		{"switch missing name", `{switch}{case value="1"}x{/switch}`, view.CodeParseFailed},
		{"case missing value", `{switch name="x"}{case}x{/switch}`, view.CodeParseFailed},
		{"case dynamic value", `{switch name="x"}{case value=":fn()"}x{/switch}`, view.CodeParseFailed},
		{"duplicate default", `{switch name="x"}{default /}a{default /}b{/switch}`, view.CodeParseFailed},
		{"case after default", `{switch name="x"}{default /}a{case value="1"}b{/switch}`, view.CodeParseFailed},
		{"compare bad type", `{compare name="x" value="1" type="like"}x{/compare}`, view.CodeParseFailed},
		{"compare missing value", `{compare name="x"}x{/compare}`, view.CodeParseFailed},
		{"compare dynamic value", `{compare name="x" value=":fn()"}x{/compare}`, view.CodeParseFailed},
		{"range bad type", `{range name="x" value="1" type="eq"}x{/range}`, view.CodeParseFailed},
		{"range empty literal", `{range name="x" value=""}x{/range}`, view.CodeParseFailed},
		{"between one bound", `{between name="x" value="1"}x{/between}`, view.CodeParseFailed},
		{"between empty bound", `{between name="x" value="1,"}x{/between}`, view.CodeParseFailed},
		{"in empty item", `{in name="x" value="1,,2"}x{/in}`, view.CodeParseFailed},
		{"sugar type mismatch", `{in name="x" value="1" type="notin"}x{/in}`, view.CodeParseFailed},
		{"volist bad offset", `{volist name="xs" id="v" offset="-1"}{$v}{/volist}`, view.CodeParseFailed},
		{"volist bad length", `{volist name="xs" id="v" length="x"}{$v}{/volist}`, view.CodeParseFailed},
		{"volist bad mod", `{volist name="xs" id="v" mod="0"}{$v}{/volist}`, view.CodeParseFailed},
		{"volist mod shadows id", `{volist name="xs" id="mod" mod="2"}{$mod}{/volist}`, view.CodeParseFailed},
		{"include var without value", `{include file="p" var="x" /}`, view.CodeParseFailed},
		{"include value without var", `{include file="p" value="x" /}`, view.CodeParseFailed},
		{"include bad var", `{include file="p" var="__x" value="x" /}`, view.CodeParseFailed},
		{"include bad value path", `{include file="p" var="x" value="$a b" /}`, view.CodeParseFailed},
		{"include dynamic value", `{include file="p" var="x" value=":fn()" /}`, view.CodeParseFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"a.html": tc.src, "p.html": "p"}
			_, err := renderSrc(t, files, "a", nil, nil)
			if err == nil {
				t.Fatalf("期望错误 %s", tc.code)
			}
			if got := codeOf(t, err); got != tc.code {
				t.Fatalf("错误码=%s want=%s err=%v", got, tc.code, err)
			}
			var ee *errs.Error
			if errors.As(err, &ee) && len(ee.Meta) != 0 {
				t.Fatalf("定位信息不得进入 Meta: %v", ee.Meta)
			}
		})
	}
}

func TestL2ErrorPosition(t *testing.T) {
	files := map[string]string{
		"a.html": "line1\n{compare name=\"x\" value=\"1\" type=\"bad\"}x{/compare}\n",
	}
	_, err := renderSrc(t, files, "a", nil, nil)
	if err == nil || codeOf(t, err) != view.CodeParseFailed {
		t.Fatalf("期望 parse_failed，得到 %v", err)
	}
	cause := errors.Unwrap(err)
	if cause == nil || !strings.Contains(cause.Error(), "a.html") || !strings.Contains(cause.Error(), "Line:   2") {
		t.Fatalf("错误定位不正确: %v", cause)
	}
}

func TestL2SwitchCaseClosingTagEquivalence(t *testing.T) {
	closed := map[string]string{
		"a.html": `{switch name="status"}{case value="1"}one{/case}{case value="1|3"}one-three{/case}{case value="$other"}other{/case}{default /}none{/switch}`,
	}
	open := map[string]string{
		"a.html": `{switch name="status"}{case value="1"}one{case value="1|3"}one-three{case value="$other"}other{default /}none{/switch}`,
	}
	for _, data := range []map[string]any{
		{"status": 1, "other": 1},
		{"status": 3},
		{"status": 2, "other": 2},
		{"status": 9},
	} {
		gotClosed := mustRender(t, closed, "a", data)
		want := mustRender(t, open, "a", data)
		if gotClosed != want {
			t.Fatalf("带 {/case} 与无闭合输出不一致 data=%v closed=%q open=%q", data, gotClosed, want)
		}
	}
	nested := map[string]string{
		"a.html": `{switch name="outer"}{case value="1"}{if condition="$ok"}ok{/if}{switch name="inner"}{case value="x"}X{/case}{default /}Y{/switch}{/case}{default /}other{/switch}`,
	}
	if got := mustRender(t, nested, "a", map[string]any{"outer": 1, "ok": 1, "inner": "x"}); got != "okX" {
		t.Fatalf("嵌套 case 闭合输出=%q", got)
	}
}

func TestL2UnsupportedStillBlocked(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"raw filter": {"a.html": `{$x|raw}`},
		"php tag":    {"a.html": `{php}echo 1;{/php}`},
		"load tag":   {"a.html": `{load href="/a.css"}`},
		"defined":    {"a.html": `{defined name="X"}x{/defined}`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := renderSrc(t, files, "a", map[string]any{"x": "<b>"}, nil)
			switch name {
			case "load tag":
				if err != nil {
					t.Fatalf("不在白名单的标签应按普通文本保留: %v", err)
				}
				if !strings.Contains(got, "{") {
					t.Fatalf("期望保留原文，得到 %q", got)
				}
			default:
				if err == nil {
					t.Fatalf("%s 仍应不可用，输出 %q", name, got)
				}
			}
		})
	}
}
