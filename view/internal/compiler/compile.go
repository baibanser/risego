package compiler

import (
	"fmt"
	"strings"

	"github.com/baibanser/risego/v2/view/internal/parser"
	"github.com/baibanser/risego/v2/view/internal/tmplerr"
)

// xnode 是展开后的节点：保留原始源位置与 include 调用链。
type xnode struct {
	pos         parser.Pos
	text        *parser.TextNode
	v           *parser.VarNode
	content     *parser.ContentNode
	tag         *parser.TagNode
	children    []xnode
	chain       []string
	includeBind *includeBinding
}

// includeBinding 是 include var/value 的编译期作用域绑定；
// value 在进入包含片段时按外层 scope 求值，仅绑定在片段内部。
type includeBinding struct {
	name     string
	rawValue string
	namePos  parser.Pos
	valuePos parser.Pos
}

type compiler struct {
	entry    *Template
	resolve  ResolveFunc
	opt      Options
	lines    map[string][]string
	seenDeps map[string]bool
}

func newCompiler(entry *Template, resolve ResolveFunc, opt Options) *compiler {
	c := &compiler{
		entry:    entry,
		resolve:  resolve,
		opt:      opt,
		lines:    make(map[string][]string),
		seenDeps: make(map[string]bool),
	}
	if entry != nil && entry.Program != nil {
		c.lines[entry.Name] = entry.Program.Lines
	}
	if c.opt.MaxIncludeDepth <= 0 {
		c.opt.MaxIncludeDepth = 32
	}
	if c.opt.MaxExtendDepth <= 0 {
		c.opt.MaxExtendDepth = 8
	}
	return c
}

func (c *compiler) errAt(pos parser.Pos, chain []string, code, format string, args ...any) *tmplerr.Error {
	lines := c.lines[pos.File]
	e := tmplerr.New(code, pos.File, pos.Line, pos.Col, tmplerr.Snippet(lines, pos.Line),
		fmt.Sprintf(format, args...), nil)
	return e.WithChain(chain)
}

func (c *compiler) resolveTpl(name string) (*Template, bool) {
	if c.resolve == nil {
		return nil, false
	}
	t, ok := c.resolve(name)
	if !ok || t == nil || t.Program == nil {
		return nil, false
	}
	c.lines[t.Name] = t.Program.Lines
	c.seenDeps[t.Name] = true
	return t, true
}

type directives struct {
	extend *parser.TagNode
	layout *parser.TagNode
}

// scanDirectives 提取顶层 {extend}/{layout} 指令并校验互斥。
func (c *compiler) scanDirectives(nodes []parser.Node, chain []string) ([]parser.Node, directives, *tmplerr.Error) {
	var rest []parser.Node
	var d directives
	for _, node := range nodes {
		tag, ok := node.(*parser.TagNode)
		if !ok {
			rest = append(rest, node)
			continue
		}
		switch tag.Name {
		case "extend":
			if d.extend != nil {
				return nil, d, c.errAt(tag.Pos, chain, tmplerr.CodeParseFailed, "模板只能声明一个 {extend} 指令")
			}
			d.extend = tag
		case "layout":
			if d.layout != nil {
				return nil, d, c.errAt(tag.Pos, chain, tmplerr.CodeParseFailed, "模板只能声明一个 {layout} 指令")
			}
			d.layout = tag
		default:
			rest = append(rest, node)
		}
	}
	if d.extend != nil && d.layout != nil {
		return nil, d, c.errAt(d.layout.Pos, chain, tmplerr.CodeParseFailed,
			"{layout} 与 {extend} 不能在同一模板中同时使用")
	}
	return rest, d, nil
}

func cloneChain(chain []string) []string {
	if len(chain) == 0 {
		return nil
	}
	out := make([]string, len(chain))
	copy(out, chain)
	return out
}

func topCtx(tpl *Template) convCtx {
	return convCtx{includeStack: []string{tpl.Name}}
}

type convCtx struct {
	includeStack []string
	chain        []string
	depth        int
}

// convertTemplate 把 parser AST 转换为展开 include 后的 xnode 树（保留 block 标签）。
func (c *compiler) convertTemplate(tpl *Template, nodes []parser.Node, ctx convCtx) ([]xnode, *tmplerr.Error) {
	var out []xnode
	for _, node := range nodes {
		switch n := node.(type) {
		case *parser.TextNode:
			out = append(out, xnode{pos: n.Pos, text: n, chain: cloneChain(ctx.chain)})
		case *parser.VarNode:
			out = append(out, xnode{pos: n.Pos, v: n, chain: cloneChain(ctx.chain)})
		case *parser.ContentNode:
			out = append(out, xnode{pos: n.Pos, content: n, chain: cloneChain(ctx.chain)})
		case *parser.TagNode:
			switch n.Name {
			case "extend", "layout":
				return nil, c.errAt(n.Pos, ctx.chain, tmplerr.CodeParseFailed,
					"{%s} 指令只能出现在模板顶层", n.Name)
			case "include":
				attr, ok := n.Attr("file")
				if !ok || strings.TrimSpace(attr.Value) == "" {
					return nil, c.errAt(n.Pos, ctx.chain, tmplerr.CodeParseFailed, "{include} 缺少 file 属性")
				}
				target, ok := c.resolveTpl(attr.Value)
				if !ok {
					return nil, c.errAt(n.Pos, ctx.chain, tmplerr.CodeNotFound, "include 引用的模板 %q 不存在", attr.Value)
				}
				for _, s := range ctx.includeStack {
					if s == target.Name {
						return nil, c.errAt(n.Pos, ctx.chain, tmplerr.CodeCycle, "include 引用存在循环: %s", target.Name)
					}
				}
				if ctx.depth+1 > c.opt.MaxIncludeDepth {
					return nil, c.errAt(n.Pos, ctx.chain, tmplerr.CodeDepthExceeded,
						"include 展开深度超过上限 %d", c.opt.MaxIncludeDepth)
				}
				targetRest, td, derr := c.scanDirectives(target.Program.Nodes, ctx.chain)
				if derr != nil {
					return nil, derr
				}
				if td.extend != nil || td.layout != nil {
					return nil, c.errAt(n.Pos, ctx.chain, tmplerr.CodeParseFailed,
						"include 片段 %q 不支持 {extend}/{layout} 指令", target.Name)
				}
				newChain := append(cloneChain(ctx.chain), tpl.Name)
				sub, err := c.convertTemplate(target, targetRest, convCtx{
					includeStack: append(append([]string(nil), ctx.includeStack...), target.Name),
					chain:        newChain,
					depth:        ctx.depth + 1,
				})
				if err != nil {
					return nil, err
				}
				varAttr, hasVar := n.Attr("var")
				valAttr, hasVal := n.Attr("value")
				if hasVar || hasVal {
					if !hasVar {
						return nil, c.errAt(valAttr.Pos, ctx.chain, tmplerr.CodeParseFailed,
							"{include} 的 value 属性必须与 var 属性成对出现")
					}
					if !hasVal {
						return nil, c.errAt(varAttr.Pos, ctx.chain, tmplerr.CodeParseFailed,
							"{include} 的 var 属性必须与 value 属性成对出现")
					}
					name := strings.TrimSpace(varAttr.Value)
					if !validIdent(name) || strings.HasPrefix(name, "__") {
						return nil, c.errAt(varAttr.Pos, ctx.chain, tmplerr.CodeParseFailed,
							"{include} 的 var 属性 %q 不是合法的变量名", name)
					}
					raw := valAttr.Value
					trimmed := strings.TrimSpace(raw)
					if strings.HasPrefix(trimmed, ":") {
						return nil, c.errAt(valAttr.Pos, ctx.chain, tmplerr.CodeParseFailed,
							"{include} 的 value 只支持字面量或简单变量路径（以 $ 开头）")
					}
					if strings.HasPrefix(trimmed, "$") {
						if _, ok := parsePathAttr(strings.TrimPrefix(trimmed, "$")); !ok {
							return nil, c.errAt(valAttr.Pos, ctx.chain, tmplerr.CodeParseFailed,
								"{include} 的 value 不是合法的变量路径 %q", raw)
						}
					}
					out = append(out, xnode{
						pos:      n.Pos,
						children: sub,
						chain:    cloneChain(ctx.chain),
						includeBind: &includeBinding{
							name:     name,
							rawValue: raw,
							namePos:  varAttr.Pos,
							valuePos: valAttr.Pos,
						},
					})
					continue
				}
				out = append(out, sub...)
			default:
				children, err := c.convertTemplate(tpl, n.Body, ctx)
				if err != nil {
					return nil, err
				}
				cp := *n
				cp.Body = nil
				out = append(out, xnode{
					pos:      n.Pos,
					tag:      &cp,
					children: children,
					chain:    cloneChain(ctx.chain),
				})
			}
		}
	}
	return out, nil
}

// expandEntry 展开入口模板的结构指令（extend/layout/include）。
func (c *compiler) expandEntry(entry *Template) ([]xnode, *tmplerr.Error) {
	rest, d, err := c.scanDirectives(entry.Program.Nodes, nil)
	if err != nil {
		return nil, err
	}
	if d.extend != nil {
		return c.expandExtend(entry, rest, d.extend)
	}
	if d.layout != nil {
		nameAttr, ok := d.layout.Attr("name")
		if !ok {
			return nil, c.errAt(d.layout.Pos, nil, tmplerr.CodeParseFailed, "{layout} 缺少 name 属性")
		}
		if strings.TrimSpace(nameAttr.Value) == "" {
			// {layout name="" /}：显式关闭布局
			return c.plainTree(entry, rest)
		}
		return c.expandLayout(entry, rest, d.layout, nameAttr.Value)
	}
	return c.plainTree(entry, rest)
}

// plainTree 转换无继承/布局模板，并校验同模板内 block 不重复。
func (c *compiler) plainTree(entry *Template, rest []parser.Node) ([]xnode, *tmplerr.Error) {
	tree, err := c.convertTemplate(entry, rest, topCtx(entry))
	if err != nil {
		return nil, err
	}
	if _, _, berr := c.collectOwnBlocks(tree); berr != nil {
		return nil, berr
	}
	return tree, nil
}

func replaceContent(nodes []xnode, content []xnode) []xnode {
	var out []xnode
	for _, n := range nodes {
		if n.content != nil {
			out = append(out, content...)
			continue
		}
		if len(n.children) > 0 {
			nc := n
			nc.children = replaceContent(n.children, content)
			out = append(out, nc)
			continue
		}
		out = append(out, n)
	}
	return out
}

func (c *compiler) expandLayout(entry *Template, entryRest []parser.Node, dir *parser.TagNode, layoutName string) ([]xnode, *tmplerr.Error) {
	content, err := c.plainTree(entry, entryRest)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{entry.Name: true}
	curName := layoutName
	dirPos := dir.Pos
	dirChain := []string(nil)
	depth := 0
	for {
		depth++
		if depth > c.opt.MaxExtendDepth {
			return nil, c.errAt(dirPos, dirChain, tmplerr.CodeDepthExceeded,
				"布局嵌套深度超过上限 %d", c.opt.MaxExtendDepth)
		}
		lt, ok := c.resolveTpl(curName)
		if !ok {
			return nil, c.errAt(dirPos, dirChain, tmplerr.CodeNotFound, "布局模板 %q 不存在", curName)
		}
		if seen[lt.Name] {
			return nil, c.errAt(dirPos, dirChain, tmplerr.CodeCycle, "布局引用存在循环: %s", lt.Name)
		}
		seen[lt.Name] = true
		lrest, ld, lerr := c.scanDirectives(lt.Program.Nodes, dirChain)
		if lerr != nil {
			return nil, lerr
		}
		if ld.extend != nil {
			return nil, c.errAt(ld.extend.Pos, dirChain, tmplerr.CodeParseFailed,
				"布局模板不支持 {extend} 指令")
		}
		ltree, cerr := c.plainTree(lt, lrest)
		if cerr != nil {
			return nil, cerr
		}
		content = replaceContent(ltree, content)
		if ld.layout == nil {
			return content, nil
		}
		na, has := ld.layout.Attr("name")
		if !has {
			return nil, c.errAt(ld.layout.Pos, dirChain, tmplerr.CodeParseFailed, "{layout} 缺少 name 属性")
		}
		if strings.TrimSpace(na.Value) == "" {
			return content, nil
		}
		curName = na.Value
		dirPos = ld.layout.Pos
	}
}

type blockItem struct {
	name string
	node xnode
}

func (c *compiler) collectOwnBlocks(nodes []xnode) (map[string]blockItem, []string, *tmplerr.Error) {
	blocks := make(map[string]blockItem)
	var order []string
	var walk func([]xnode) *tmplerr.Error
	walk = func(ns []xnode) *tmplerr.Error {
		for _, n := range ns {
			if n.tag != nil && n.tag.Name == "block" {
				attr, ok := n.tag.Attr("name")
				name := strings.TrimSpace(attr.Value)
				if !ok || !validBlockName(name) {
					return c.errAt(n.pos, n.chain, tmplerr.CodeParseFailed, "{block} 缺少合法的 name 属性")
				}
				if _, dup := blocks[name]; dup {
					return c.errAt(n.pos, n.chain, tmplerr.CodeDuplicateBlock, "同一模板内 block %q 重复定义", name)
				}
				blocks[name] = blockItem{name: name, node: n}
				order = append(order, name)
			}
			if len(n.children) > 0 {
				if err := walk(n.children); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(nodes); err != nil {
		return nil, nil, err
	}
	return blocks, order, nil
}

func validBlockName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		ok := (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
		if !ok {
			return false
		}
	}
	return true
}

type extendItem struct {
	tpl    *Template
	tree   []xnode
	blocks map[string]blockItem
	order  []string
}

func (c *compiler) expandExtend(entry *Template, entryRest []parser.Node, ext *parser.TagNode) ([]xnode, *tmplerr.Error) {
	var items []*extendItem
	curTpl := entry
	curRest := entryRest
	curDir := ext
	seen := map[string]bool{entry.Name: true}
	edges := 0
	for {
		tree, err := c.convertTemplate(curTpl, curRest, topCtx(curTpl))
		if err != nil {
			return nil, err
		}
		blocks, order, berr := c.collectOwnBlocks(tree)
		if berr != nil {
			return nil, berr
		}
		items = append(items, &extendItem{tpl: curTpl, tree: tree, blocks: blocks, order: order})
		if curDir == nil {
			break
		}
		nameAttr, ok := curDir.Attr("name")
		if !ok || strings.TrimSpace(nameAttr.Value) == "" {
			return nil, c.errAt(curDir.Pos, nil, tmplerr.CodeParseFailed, "{extend} 缺少 name 属性")
		}
		edges++
		if edges > c.opt.MaxExtendDepth {
			return nil, c.errAt(curDir.Pos, nil, tmplerr.CodeDepthExceeded,
				"模板继承链超过最大深度 %d", c.opt.MaxExtendDepth)
		}
		parent, ok := c.resolveTpl(nameAttr.Value)
		if !ok {
			return nil, c.errAt(curDir.Pos, nil, tmplerr.CodeNotFound, "父模板 %q 不存在", nameAttr.Value)
		}
		if seen[parent.Name] {
			return nil, c.errAt(curDir.Pos, nil, tmplerr.CodeCycle, "模板继承存在循环: %s", parent.Name)
		}
		seen[parent.Name] = true
		prest, pd, perr := c.scanDirectives(parent.Program.Nodes, nil)
		if perr != nil {
			return nil, perr
		}
		if pd.layout != nil {
			return nil, c.errAt(pd.layout.Pos, nil, tmplerr.CodeParseFailed,
				"extend 继承链中不支持 {layout} 指令")
		}
		curTpl = parent
		curRest = prest
		curDir = pd.extend
	}
	if len(items) < 2 {
		// 入口模板没有实际父模板（上方循环至少会解析一次父模板），此处仅作防御
		return items[0].tree, nil
	}
	base := items[len(items)-1]
	baseNames := make(map[string]bool, len(base.blocks))
	for name := range base.blocks {
		baseNames[name] = true
	}
	overrides := make(map[string]xnode)
	// 叶子模板优先：items[0] 是入口
	for i := 0; i < len(items)-1; i++ {
		it := items[i]
		for _, name := range it.order {
			if !baseNames[name] {
				bi := it.blocks[name]
				return nil, c.errAt(bi.node.pos, bi.node.chain, tmplerr.CodeUnknownBlock,
					"子模板定义了父模板中不存在的 block %q", name)
			}
			if _, exists := overrides[name]; !exists {
				overrides[name] = it.blocks[name].node
			}
		}
	}
	return c.resolveExtendNodes(base.tree, overrides, map[string]bool{})
}

func (c *compiler) resolveExtendNodes(nodes []xnode, overrides map[string]xnode, stack map[string]bool) ([]xnode, *tmplerr.Error) {
	var out []xnode
	for _, n := range nodes {
		if n.tag != nil && n.tag.Name == "block" {
			attr, _ := n.tag.Attr("name")
			name := strings.TrimSpace(attr.Value)
			if ov, ok := overrides[name]; ok && !stack[name] {
				stack[name] = true
				children, err := c.resolveExtendNodes(ov.children, overrides, stack)
				delete(stack, name)
				if err != nil {
					return nil, err
				}
				out = append(out, children...)
				continue
			}
			children, err := c.resolveExtendNodes(n.children, overrides, stack)
			if err != nil {
				return nil, err
			}
			out = append(out, children...)
			continue
		}
		if len(n.children) > 0 {
			children, err := c.resolveExtendNodes(n.children, overrides, stack)
			if err != nil {
				return nil, err
			}
			nc := n
			nc.children = children
			out = append(out, nc)
			continue
		}
		out = append(out, n)
	}
	return out, nil
}
