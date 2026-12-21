package parser

import (
	"strings"

	"github.com/baibanser/risego/v2/view/internal/tmplerr"
)

// Parse 解析模板源码为 AST。错误为带定位的 *tmplerr.Error。
func Parse(file string, src []byte) (*Program, *tmplerr.Error) {
	l := newLocator(file, src)
	toks, err := l.lex()
	if err != nil {
		return nil, err
	}
	p := &parser{l: l, toks: toks}
	root := &TagNode{Name: ""}
	frames := []frame{{tag: root, body: &root.Body}}
	push := func() *frame { return &frames[len(frames)-1] }

	for {
		tok := p.next()
		switch tok.Kind {
		case TokEOF:
			if len(frames) > 1 {
				open := frames[len(frames)-1].tag
				return nil, l.errAt(open.PosOffset, "标签 {%s} 未闭合", open.Name)
			}
			return &Program{File: file, Lines: l.lines, Nodes: root.Body}, nil
		case TokText:
			pos := l.posAt(tok.Start)
			*push().body = append(*push().body, &TextNode{Pos: pos, Text: tok.Raw})
		case TokContent:
			pos := l.posAt(tok.Start)
			*push().body = append(*push().body, &ContentNode{Pos: pos})
		case TokVar:
			vn, err := p.parseVar(tok)
			if err != nil {
				return nil, err
			}
			*push().body = append(*push().body, vn)
		case TokEndTag:
			name := strings.TrimSpace(tok.Raw)
			if len(frames) == 1 {
				return nil, l.errAt(tok.Start, "多余的闭合标签 {/%s}", name)
			}
			topFrame := &frames[len(frames)-1]
			top := topFrame.tag
			if name == "case" && top.Name == "switch" {
				if !topFrame.branchCase || !topFrame.branchOpen {
					return nil, l.errAt(tok.Start, "多余的闭合标签 {/case}")
				}
				topFrame.branchOpen = false
				continue
			}
			if top.Name != name {
				return nil, l.errAt(tok.Start, "标签 {%s} 与闭合标签 {/%s} 不匹配", top.Name, name)
			}
			top.End = l.posAt(tok.Start)
			frames = frames[:len(frames)-1]
		case TokTag:
			tag, err := p.parseTag(tok)
			if err != nil {
				return nil, err
			}
			switch {
			case tag.Name == "case" || tag.Name == "default":
				topFrame := push()
				if topFrame.tag.Name != "switch" {
					return nil, l.errAt(tag.PosOffset, "标签 {%s} 只能出现在 {switch} 内", tag.Name)
				}
				topFrame.branchCase = tag.Name == "case"
				topFrame.branchOpen = tag.Name == "case"
				tag.SelfClose = true
				*topFrame.body = append(*topFrame.body, tag)
			case tag.Name == "elseif" || tag.Name == "else":
				top := frames[len(frames)-1].tag
				if top.Name != "if" {
					return nil, l.errAt(tag.PosOffset, "标签 {%s} 只能出现在 {if} 内", tag.Name)
				}
				*push().body = append(*push().body, tag)
			case BlockTags[tag.Name]:
				if tag.SelfClose {
					return nil, l.errAt(tag.PosOffset, "标签 {%s} 需要闭合标签 {/%s}", tag.Name, tag.Name)
				}
				*push().body = append(*push().body, tag)
				frames = append(frames, frame{tag: tag, body: &tag.Body})
			default:
				// include / extend / layout 为自闭合指令（允许省略 /）
				tag.SelfClose = true
				*push().body = append(*push().body, tag)
			}
		}
	}
}

type frame struct {
	tag        *TagNode
	body       *[]Node
	branchCase bool // switch frame：最近分支是否为 case（而非 default/尚未出现）
	branchOpen bool // switch frame：最近 case 尚未遇到 {/case} 可选闭合标签
}

type parser struct {
	l    *locator
	toks []Token
	i    int
}

func (p *parser) next() Token {
	if p.i >= len(p.toks) {
		return Token{Kind: TokEOF}
	}
	t := p.toks[p.i]
	p.i++
	return t
}

// parseTag 解析 {name attr="value" /}。
func (p *parser) parseTag(tok Token) (*TagNode, *tmplerr.Error) {
	raw := tok.Raw
	base := tok.Start + 1 // raw[0] 在源码中的偏移
	i := 0
	skipWS := func() {
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
	}
	skipWS()
	start := i
	for i < len(raw) && isIdentPart(raw[i]) {
		i++
	}
	if start == i {
		return nil, p.l.errAt(tok.Start, "标签缺少名称")
	}
	name := raw[start:i]
	node := &TagNode{
		Pos:       p.l.posAt(tok.Start),
		PosOffset: tok.Start,
		Name:      name,
	}
	seen := make(map[string]bool)
	for {
		skipWS()
		if i >= len(raw) {
			break
		}
		if raw[i] == '/' {
			node.SelfClose = true
			i++
			continue
		}
		// 属性名
		nameStart := i
		for i < len(raw) && (isIdentPart(raw[i]) || raw[i] == '-') {
			i++
		}
		if nameStart == i {
			return nil, p.l.errAt(base+i, "标签 {%s} 的属性语法错误", name)
		}
		attrName := raw[nameStart:i]
		skipWS()
		if i >= len(raw) || raw[i] != '=' {
			return nil, p.l.errAt(base+nameStart, "属性 %s 缺少 =\"值\"", attrName)
		}
		i++
		skipWS()
		if i >= len(raw) || (raw[i] != '"' && raw[i] != '\'') {
			return nil, p.l.errAt(base+i, "属性 %s 的值必须使用引号包裹", attrName)
		}
		quote := raw[i]
		i++
		valStart := i
		var sb strings.Builder
		for i < len(raw) && raw[i] != quote {
			if raw[i] == '\\' && i+1 < len(raw) {
				sb.WriteByte(raw[i+1])
				i += 2
				continue
			}
			sb.WriteByte(raw[i])
			i++
		}
		if i >= len(raw) {
			return nil, p.l.errAt(base+valStart, "属性 %s 的引号未闭合", attrName)
		}
		valOff := base + valStart
		i++ // 跳过闭合引号
		if seen[attrName] {
			return nil, p.l.errAt(base+nameStart, "标签 {%s} 的属性 %s 重复", name, attrName)
		}
		seen[attrName] = true
		node.Attrs = append(node.Attrs, Attr{
			Name:  attrName,
			Value: sb.String(),
			Pos:   p.l.posAt(valOff),
		})
	}
	return node, nil
}

// parseVar 解析 {$path|filter="arg"}。
func (p *parser) parseVar(tok Token) (*VarNode, *tmplerr.Error) {
	raw := tok.Raw // 以 '$' 开头
	base := tok.Start + 1
	if len(raw) == 0 || raw[0] != '$' {
		return nil, p.l.errAt(tok.Start, "非法的变量输出")
	}
	parts := splitUnquoted(raw, '|')
	pathPart := strings.TrimSpace(parts[0])
	if !strings.HasPrefix(pathPart, "$") || len(pathPart) < 2 {
		return nil, p.l.errAt(tok.Start, "变量名不能为空")
	}
	segs := strings.Split(pathPart[1:], ".")
	path := make([]string, 0, len(segs))
	for idx, s := range segs {
		s = strings.TrimSpace(s)
		if idx == 0 {
			if !isIdentToken(s) {
				return nil, p.l.errAt(base, "非法的变量名 %q", s)
			}
		} else if s == "" || !isPathSegment(s) {
			return nil, p.l.errAt(base, "非法的变量路径 %q", pathPart)
		}
		path = append(path, s)
	}
	vn := &VarNode{Pos: p.l.posAt(tok.Start), Path: path}
	for _, fp := range parts[1:] {
		f := strings.TrimSpace(fp)
		if f == "" {
			return nil, p.l.errAt(tok.Start, "空的过滤器")
		}
		filter, err := p.parseFilter(f, tok, base)
		if err != nil {
			return nil, err
		}
		vn.Filters = append(vn.Filters, filter)
	}
	return vn, nil
}

func isPathSegment(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isIdentPart(s[i]) {
			return false
		}
	}
	return true
}

func (p *parser) parseFilter(raw string, tok Token, base int) (Filter, *tmplerr.Error) {
	i := 0
	for i < len(raw) && (isIdentPart(raw[i]) || raw[i] == '-') {
		i++
	}
	name := raw[:i]
	if name == "" || !isIdentToken(name) {
		return Filter{}, p.l.errAt(tok.Start, "非法的过滤器名称 %q", raw)
	}
	f := Filter{Pos: p.l.posAt(tok.Start), Name: name}
	rest := strings.TrimSpace(raw[i:])
	if rest == "" {
		return f, nil
	}
	if !strings.HasPrefix(rest, "=") {
		return Filter{}, p.l.errAt(base, "过滤器 %s 的参数语法错误", name)
	}
	rest = strings.TrimSpace(rest[1:])
	if len(rest) < 2 || (rest[0] != '"' && rest[0] != '\'') {
		return Filter{}, p.l.errAt(base, "过滤器 %s 的参数必须使用引号包裹", name)
	}
	quote := rest[0]
	if rest[len(rest)-1] != quote {
		return Filter{}, p.l.errAt(base, "过滤器 %s 的参数引号未闭合", name)
	}
	var sb strings.Builder
	for i := 1; i < len(rest)-1; i++ {
		if rest[i] == '\\' && i+2 < len(rest) {
			sb.WriteByte(rest[i+1])
			i++
			continue
		}
		sb.WriteByte(rest[i])
	}
	f.Arg = sb.String()
	f.HasArg = true
	return f, nil
}

// splitUnquoted 按分隔符切分，忽略引号内的分隔符。
func splitUnquoted(s string, sep byte) []string {
	var out []string
	var quote byte
	start := 0
	for i := 0; i < len(s); i++ {
		b := s[i]
		if quote != 0 {
			if b == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if b == quote {
				quote = 0
			}
			continue
		}
		if b == '"' || b == '\'' {
			quote = b
			continue
		}
		if b == sep {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}
