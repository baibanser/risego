package parser

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2/view/internal/tmplerr"
)

// ParseCondition 解析条件属性值中的受限表达式。
// start 是属性值在源文件中的起始位置，lines 用于错误片段。
func ParseCondition(file, value string, start Pos, lines []string) (Expr, *tmplerr.Error) {
	ep := &exprParser{file: file, src: value, base: start, lines: lines}
	ep.scanAll()
	if ep.err != nil {
		return nil, ep.err
	}
	ep.read()
	expr := ep.parseOr()
	if ep.err != nil {
		return nil, ep.err
	}
	if ep.tok.kind != etEOF {
		return nil, ep.errAt(ep.tok.off, "表达式含有多余内容 %q", ep.tok.text)
	}
	return expr, nil
}

type etKind int

const (
	etEOF etKind = iota
	etIdent
	etNumber
	etString
	etVar
	etOp
	etLParen
	etRParen
	etComma
	etDot
)

type exprTok struct {
	kind etKind
	text string
	val  any
	off  int
}

type exprParser struct {
	file  string
	src   string
	base  Pos
	lines []string

	toks []exprTok
	pos  int
	tok  exprTok
	err  *tmplerr.Error
}

func (p *exprParser) posAt(off int) Pos {
	line, col := p.base.Line, p.base.Col
	if line <= 0 {
		line = 1
	}
	if col <= 0 {
		col = 1
	}
	if off > len(p.src) {
		off = len(p.src)
	}
	for i := 0; i < off; i++ {
		if p.src[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return Pos{File: p.file, Line: line, Col: col}
}

func (p *exprParser) errAt(off int, format string, args ...any) *tmplerr.Error {
	pos := p.posAt(off)
	return tmplerr.New(tmplerr.CodeParseFailed, p.file, pos.Line, pos.Col,
		tmplerr.Snippet(p.lines, pos.Line), fmt.Sprintf(format, args...), nil)
}

func (p *exprParser) scanAll() {
	s := p.src
	i := 0
	add := func(t exprTok) { p.toks = append(p.toks, t) }
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		switch c {
		case '(':
			add(exprTok{kind: etLParen, text: "(", off: i})
			i++
			continue
		case ')':
			add(exprTok{kind: etRParen, text: ")", off: i})
			i++
			continue
		case ',':
			add(exprTok{kind: etComma, text: ",", off: i})
			i++
			continue
		case '.':
			add(exprTok{kind: etDot, text: ".", off: i})
			i++
			continue
		case '$':
			add(exprTok{kind: etVar, text: "$", off: i})
			i++
			continue
		case '\'', '"':
			quote := c
			start := i
			i++
			var sb strings.Builder
			closed := false
			for i < len(s) {
				if s[i] == '\\' && i+1 < len(s) {
					switch s[i+1] {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					default:
						sb.WriteByte(s[i+1])
					}
					i += 2
					continue
				}
				if s[i] == quote {
					i++
					closed = true
					break
				}
				sb.WriteByte(s[i])
				i++
			}
			if !closed {
				p.err = p.errAt(start, "字符串字面量引号未闭合")
				return
			}
			add(exprTok{kind: etString, text: s[start:i], val: sb.String(), off: start})
			continue
		}
		if c >= '0' && c <= '9' {
			start := i
			hasDot := false
			for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || (s[i] == '.' && !hasDot)) {
				if s[i] == '.' {
					// 仅小数点后跟数字才视为浮点数
					if i+1 >= len(s) || s[i+1] < '0' || s[i+1] > '9' {
						break
					}
					hasDot = true
				}
				i++
			}
			text := s[start:i]
			var val any
			if hasDot {
				f, err := strconv.ParseFloat(text, 64)
				if err != nil {
					p.err = p.errAt(start, "非法数字字面量 %q", text)
					return
				}
				val = f
			} else {
				n, err := strconv.ParseInt(text, 10, 64)
				if err != nil {
					p.err = p.errAt(start, "非法数字字面量 %q", text)
					return
				}
				val = n
			}
			add(exprTok{kind: etNumber, text: text, val: val, off: start})
			continue
		}
		if isIdentStart(c) {
			start := i
			for i < len(s) && isIdentPart(s[i]) {
				i++
			}
			add(exprTok{kind: etIdent, text: s[start:i], off: start})
			continue
		}
		// 运算符
		two := ""
		if i+1 < len(s) {
			two = s[i : i+2]
		}
		switch two {
		case "==", "!=", ">=", "<=", "&&", "||":
			add(exprTok{kind: etOp, text: two, off: i})
			i += 2
			continue
		}
		switch c {
		case '>', '<', '!':
			add(exprTok{kind: etOp, text: string(c), off: i})
			i++
			continue
		}
		p.err = p.errAt(i, "表达式中出现非法字符 %q", string(c))
		return
	}
	add(exprTok{kind: etEOF, off: len(s)})
}

func (p *exprParser) read() {
	if p.pos < len(p.toks) {
		p.tok = p.toks[p.pos]
		p.pos++
		return
	}
	p.tok = exprTok{kind: etEOF, off: len(p.src)}
}

func (p *exprParser) parseOr() Expr {
	left := p.parseAnd()
	for p.err == nil && p.tok.kind == etOp && p.tok.text == "||" {
		op := p.tok
		p.read()
		right := p.parseAnd()
		left = &BinaryExpr{Pos: p.posAt(op.off), Op: "||", L: left, R: right}
		if p.err != nil {
			return left
		}
	}
	return left
}

func (p *exprParser) parseAnd() Expr {
	left := p.parseCmp()
	for p.err == nil && p.tok.kind == etOp && p.tok.text == "&&" {
		op := p.tok
		p.read()
		right := p.parseCmp()
		left = &BinaryExpr{Pos: p.posAt(op.off), Op: "&&", L: left, R: right}
		if p.err != nil {
			return left
		}
	}
	return left
}

func (p *exprParser) parseCmp() Expr {
	left := p.parseUnary()
	if p.err != nil {
		return left
	}
	if p.tok.kind == etOp {
		switch p.tok.text {
		case "==", "!=", ">", "<", ">=", "<=":
			op := p.tok
			p.read()
			right := p.parseUnary()
			return &BinaryExpr{Pos: p.posAt(op.off), Op: op.text, L: left, R: right}
		}
	}
	return left
}

func (p *exprParser) parseUnary() Expr {
	if p.err != nil {
		return nil
	}
	if p.tok.kind == etOp && p.tok.text == "!" {
		op := p.tok
		p.read()
		x := p.parseUnary()
		return &UnaryExpr{Pos: p.posAt(op.off), Op: "!", X: x}
	}
	return p.parsePrimary()
}

func (p *exprParser) parsePrimary() Expr {
	if p.err != nil {
		return nil
	}
	tok := p.tok
	switch tok.kind {
	case etNumber:
		p.read()
		return &LiteralExpr{Pos: p.posAt(tok.off), Value: tok.val}
	case etString:
		p.read()
		return &LiteralExpr{Pos: p.posAt(tok.off), Value: tok.val}
	case etIdent:
		p.read()
		switch tok.text {
		case "true":
			return &LiteralExpr{Pos: p.posAt(tok.off), Value: true}
		case "false":
			return &LiteralExpr{Pos: p.posAt(tok.off), Value: false}
		case "nil", "null":
			return &LiteralExpr{Pos: p.posAt(tok.off), Value: nil}
		}
		if p.tok.kind != etLParen {
			p.err = p.errAt(tok.off, "表达式中未知标识符 %q（函数调用需带括号）", tok.text)
			return nil
		}
		p.read()
		var args []Expr
		if p.tok.kind != etRParen {
			for {
				args = append(args, p.parseOr())
				if p.err != nil {
					return nil
				}
				if p.tok.kind == etComma {
					p.read()
					continue
				}
				break
			}
		}
		if p.tok.kind != etRParen {
			p.err = p.errAt(tok.off, "函数 %s 的调用缺少右括号", tok.text)
			return nil
		}
		p.read()
		return &CallExpr{Pos: p.posAt(tok.off), Name: tok.text, Args: args}
	case etVar:
		p.read()
		var path []string
		seg := p.tok
		if seg.kind != etIdent {
			p.err = p.errAt(tok.off, "变量引用缺少名称")
			return nil
		}
		path = append(path, seg.text)
		p.read()
		for p.tok.kind == etDot {
			p.read()
			switch p.tok.kind {
			case etIdent:
				path = append(path, p.tok.text)
				p.read()
			case etNumber:
				path = append(path, p.tok.text)
				p.read()
			default:
				p.err = p.errAt(p.tok.off, "变量路径在 . 之后缺少字段名或索引")
				return nil
			}
		}
		return &VarExpr{Pos: p.posAt(tok.off), Path: path}
	case etLParen:
		p.read()
		e := p.parseOr()
		if p.err != nil {
			return nil
		}
		if p.tok.kind != etRParen {
			p.err = p.errAt(tok.off, "表达式缺少右括号")
			return nil
		}
		p.read()
		return e
	case etEOF:
		p.err = p.errAt(tok.off, "表达式不完整")
		return nil
	default:
		p.err = p.errAt(tok.off, "表达式出现意外的 %q", tok.text)
		return nil
	}
}
