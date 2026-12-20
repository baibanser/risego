package parser

import (
	"strings"
	"testing"
)

func TestParseBasicNodes(t *testing.T) {
	src := `{layout name="layout/base" /}<h1>{$title}</h1>{if condition="$a > 1"}x{else /}y{/if}` +
		`{volist name="items" id="it" key="k"}{$it.name}{/volist}` +
		`{include file="partials/header" /}{literal}{$raw}{/literal}<style>.a{color:red}</style>{{ .Go }}`
	prog, err := Parse("a.html", []byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(prog.Nodes) == 0 {
		t.Fatal("应解析出节点")
	}
	var hasLayout, hasVar, hasIf, hasVolist, hasInclude, hasText bool
	for _, n := range prog.Nodes {
		switch x := n.(type) {
		case *TagNode:
			switch x.Name {
			case "layout":
				hasLayout = true
			case "include":
				hasInclude = true
			case "if":
				hasIf = true
				if len(x.Body) < 2 {
					t.Fatalf("if body 节点数 = %d", len(x.Body))
				}
				foundElse := false
				for _, c := range x.Body {
					if cg, ok := c.(*TagNode); ok && cg.Name == "else" {
						foundElse = true
					}
				}
				if !foundElse {
					t.Fatal("if 缺少 else 分支")
				}
			case "volist":
				hasVolist = true
			}
		case *VarNode:
			hasVar = true
		case *TextNode:
			if strings.Contains(x.Text, "{$raw}") || strings.Contains(x.Text, ".a{color:red}") ||
				strings.Contains(x.Text, "{{ .Go }}") {
				hasText = true
			}
		}
	}
	if !hasLayout || !hasVar || !hasIf || !hasVolist || !hasInclude || !hasText {
		t.Fatalf("解析结果不完整: layout=%v var=%v if=%v volist=%v include=%v text=%v",
			hasLayout, hasVar, hasIf, hasVolist, hasInclude, hasText)
	}
}

func TestParseVarFilters(t *testing.T) {
	prog, err := Parse("a.html", []byte(`{$user.name|default="游客"}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	vn, ok := prog.Nodes[0].(*VarNode)
	if !ok {
		t.Fatalf("期望 VarNode，得到 %T", prog.Nodes[0])
	}
	if len(vn.Path) != 2 || vn.Path[0] != "user" || vn.Path[1] != "name" {
		t.Fatalf("路径 = %v", vn.Path)
	}
	if len(vn.Filters) != 1 || vn.Filters[0].Name != "default" || vn.Filters[0].Arg != "游客" {
		t.Fatalf("过滤器 = %+v", vn.Filters)
	}
}

func TestParseConditionExpr(t *testing.T) {
	expr, err := ParseCondition("a.html", `$user.id > 0 && ($name == "tom" || !$flag)`, Pos{File: "a.html", Line: 1, Col: 1}, []string{})
	if err != nil {
		t.Fatalf("ParseCondition: %v", err)
	}
	if _, ok := expr.(*BinaryExpr); !ok {
		t.Fatalf("期望 BinaryExpr，得到 %T", expr)
	}
}

func TestParseConditionErrorPosition(t *testing.T) {
	_, err := ParseCondition("a.html", "1 +\n  $x", Pos{File: "a.html", Line: 3, Col: 5}, []string{"l1", "l2", "l3", "l4"})
	if err == nil {
		t.Fatal("期望错误")
	}
	if err.File != "a.html" || err.Line < 3 {
		t.Fatalf("错误定位不正确: file=%s line=%d col=%d", err.File, err.Line, err.Col)
	}
}

func TestParseTagErrors(t *testing.T) {
	cases := []string{
		`{if condition="$x"}x`,
		`{if condition="$x"}x{/volist}`,
		`{$}`,
		`{$x|}`,
		`{literal}x`,
		`{{ .x `,
	}
	for _, src := range cases {
		if _, err := Parse("bad.html", []byte(src)); err == nil {
			t.Errorf("期望解析错误: %q", src)
		}
	}
}

func FuzzLexer(f *testing.F) {
	seeds := []string{
		``, `plain`, `{$x}`, `{if condition="$a > 1"}x{else /}y{/if}`,
		`{literal}{$x}{/literal}`, `<style>.a{color:red}</style>`,
		`{{ .Go }}`, `{volist name="xs" id="v" key="k"}{$v}{/volist}`,
		`{include file="p" /}`, `{extend name="b" /}{block name="t"}x{/block}`,
		`{__CONTENT__}`, `{$x|default="d"}`, `{if condition="a && (b || !c) /}`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		l := newLocator("fuzz.html", data)
		_, _ = l.lex()
	})
}

func FuzzParser(f *testing.F) {
	seeds := []string{
		``, `{$x}`, `{$a.b.c|default="x"}`, `{if condition="$a == 1"}a{elseif condition="$b" /}b{else /}c{/if}`,
		`{volist name="xs" id="v" key="k"}{$v}{/volist}`, `{foreach name="xs" item="v"}{$v}{/foreach}`,
		`{volist name="xs" id="v" offset="1" length="2" mod="2" empty="none"}{$v}{/volist}`,
		`{switch name="s"}{case value="1|2"}A{default /}B{/switch}`,
		`{compare name="n" value="1"}c{/compare}`, `{range name="n" value="1,2" type="in"}r{/range}`,
		`{in name="n" value="1"}i{/in}`, `{between name="n" value="1,2"}b{/between}`,
		`{include file="p" /}`, `{include file="p" var="title" value="$x" /}`, `{layout name="l" /}<p>x</p>{__CONTENT__}`,
		`{extend name="b" /}{block name="t"}x{/block}`, `{literal}{$x}{/literal}`,
		`<style>.a{color:red}</style>{{ .X }}`, `{present name="x"}p{/present}`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Parse("fuzz.html", data)
	})
}

func FuzzExpr(f *testing.F) {
	seeds := []string{
		`$a`, `$a.b > 0`, `$x == "y"`, `true && !$flag`, `($a > 1 || $b < 2) && $c != nil`,
		`hasPrefix($user.role, "admin")`, `$list.0 == 1`, `1.5 >= $x`, `''`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data string) {
		_, _ = ParseCondition("fuzz.html", data, Pos{File: "fuzz.html", Line: 1, Col: 1},
			[]string{data})
	})
}
