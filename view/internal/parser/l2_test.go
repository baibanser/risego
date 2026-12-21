package parser

import "testing"

func TestParseL2Tags(t *testing.T) {
	src := `{switch name="status"}{case value="1|2"}x{case value="$v"}y{default /}z{/switch}` +
		`{compare name="n" value="1" type="eq"}c{/compare}` +
		`{range name="id" value="1,2" type="in"}r{/range}` +
		`{in name="id" value="1"}i{/in}{notin name="id" value="2"}ni{/notin}` +
		`{between name="n" value="1,2"}b{/between}{notbetween name="n" value="3,4"}nb{/notbetween}` +
		`{volist name="xs" id="v" offset="1" length="2" mod="2" empty="none"}{$v}{/volist}` +
		`{include file="p" var="title" value="$page_title" /}`
	prog, err := Parse("a.html", []byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []string{"switch", "compare", "range", "in", "notin", "between", "notbetween", "volist", "include"}
	if len(prog.Nodes) != len(want) {
		t.Fatalf("顶层节点数=%d want=%d", len(prog.Nodes), len(want))
	}
	for i, w := range want {
		tag, ok := prog.Nodes[i].(*TagNode)
		if !ok || tag.Name != w {
			t.Fatalf("节点[%d]=%T/%v want=%s", i, prog.Nodes[i], prog.Nodes[i], w)
		}
	}
	sw := prog.Nodes[0].(*TagNode)
	if len(sw.Body) == 0 {
		t.Fatal("switch body 不应为空")
	}
	var cases, defaults int
	for _, n := range sw.Body {
		tg, ok := n.(*TagNode)
		if !ok {
			continue
		}
		switch tg.Name {
		case "case":
			cases++
		case "default":
			defaults++
		}
	}
	if cases != 2 || defaults != 1 {
		t.Fatalf("switch 分支数 case=%d default=%d", cases, defaults)
	}
}

func TestParseL2StructureErrors(t *testing.T) {
	cases := []string{
		`{case value="1"}x`,
		`{default /}`,
		`{switch name="x"}{case value="1"}x`,
		`{compare name="x" value="1"}x`,
		`{range name="x" value="1"}x`,
		`{if condition="$x"}{case value="1"}x{/if}`,
		`{switch name="x"}{if condition="$a"}{case value="1"}x{/if}{/switch}`,
	}
	for _, src := range cases {
		if _, err := Parse("bad.html", []byte(src)); err == nil {
			t.Errorf("期望解析错误: %q", src)
		}
	}
}

func TestParseL2CaseClosingTag(t *testing.T) {
	valid := []string{
		`{switch name="status"}{case value="1"}one{/case}{default /}other{/switch}`,
		`{switch name="status"}{case value="1"}one{/case}{case value="2"}two{/case}{/switch}`,
		`{switch name="status"}{case value="1"}one{case value="2"}two{/case}{default /}other{/switch}`,
		`{switch name="status"}{case value="1"}{if condition="$x"}x{/if}{/case}{/switch}`,
		`{switch name="outer"}{case value="1"}{switch name="inner"}{case value="2"}y{/case}{/switch}{/case}{/switch}`,
	}
	for _, src := range valid {
		if _, err := Parse("ok.html", []byte(src)); err != nil {
			t.Fatalf("带 {/case} 写法应可解析: %q err=%v", src, err)
		}
	}
	invalid := []string{
		`{switch name="x"}{/case}{/switch}`,
		`{switch name="x"}{case value="1"}x{/case}{/case}{/switch}`,
		`{switch name="x"}{default /}{/case}{/switch}`,
		`{switch name="x"}{case value="1"}{if condition="$a"}x{/case}{/if}{/switch}`,
	}
	for _, src := range invalid {
		if _, err := Parse("bad.html", []byte(src)); err == nil {
			t.Fatalf("非法 {/case} 应解析失败: %q", src)
		}
	}
}

func TestParseL2FuzzSeeds(t *testing.T) {
	seeds := []string{
		`{switch name="status"}{case value="1|3"}A{default /}B{/switch}`,
		`{compare name="n" value="$v" type="egt"}c{/compare}`,
		`{range name="n" value="1,2" type="between"}b{/range}`,
		`{in name="id" value="1,2"}i{/in}`,
		`{notbetween name="n" value="1,2"}n{/notbetween}`,
		`{volist name="xs" id="v" offset="1" length="2" mod="2" empty="none"}{$v}{/volist}`,
		`{include file="p" var="title" value="$page_title" /}`,
	}
	for _, s := range seeds {
		if _, err := Parse("fuzz.html", []byte(s)); err != nil {
			t.Fatalf("seed %q 应可解析: %v", s, err)
		}
	}
}
