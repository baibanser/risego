package parser

import (
	"fmt"
	"strings"

	"github.com/baibanser/risego/v2/view/internal/tmplerr"
)

// TokenKind 是词法单元类型。
type TokenKind int

const (
	// TokText 是原样文本（含透传的 {{ ... }} 与 literal 内容）。
	TokText TokenKind = iota
	// TokVar 是 {$...} 变量输出。
	TokVar
	// TokTag 是 {name ...} 开放标签。
	TokTag
	// TokEndTag 是 {/name} 闭合标签。
	TokEndTag
	// TokContent 是 {__CONTENT__}。
	TokContent
	// TokEOF 结束标记。
	TokEOF
)

// Token 是词法单元；Start/End 为源文件字节偏移（End 指向 '}' 之后）。
type Token struct {
	Kind  TokenKind
	Start int
	End   int
	Raw   string // Text 为文本；Var/Tag 为花括号内内容；EndTag 为标签名
}

// 封闭的 RiseGo 标签集合（design.md §4.3；L1 + ADR-076 L2 子集）。
var tagWhitelist = map[string]bool{
	"if": true, "elseif": true, "else": true,
	"volist": true, "foreach": true, "include": true,
	"extend": true, "block": true, "layout": true, "literal": true,
	"switch": true, "case": true, "default": true,
	"present": true, "notpresent": true,
	"empty": true, "notempty": true,
	"compare": true, "range": true,
	"in": true, "notin": true, "between": true, "notbetween": true,
}

// BlockTags 是需要闭合标签的块级标签。
var BlockTags = map[string]bool{
	"if": true, "present": true, "notpresent": true,
	"empty": true, "notempty": true,
	"volist": true, "foreach": true, "block": true,
	"switch": true, "compare": true, "range": true,
	"in": true, "notin": true, "between": true, "notbetween": true,
}

type locator struct {
	file       string
	src        []byte
	lines      []string
	lineStarts []int
}

func newLocator(file string, src []byte) *locator {
	l := &locator{file: file, src: src}
	l.lines = splitLines(string(src))
	l.lineStarts = append(l.lineStarts, 0)
	for i, b := range src {
		if b == '\n' {
			l.lineStarts = append(l.lineStarts, i+1)
		}
	}
	return l
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(s, "\n")
}

// posAt 将字节偏移转换为 1 基行列位置。
func (l *locator) posAt(off int) Pos {
	if off < 0 {
		off = 0
	}
	if off > len(l.src) {
		off = len(l.src)
	}
	lo, hi := 0, len(l.lineStarts)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if l.lineStarts[mid] <= off {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	line := lo + 1
	col := off - l.lineStarts[lo] + 1
	return Pos{File: l.file, Line: line, Col: col}
}

func (l *locator) snippet(line int) string {
	return tmplerr.Snippet(l.lines, line)
}

func (l *locator) errAt(off int, format string, args ...any) *tmplerr.Error {
	p := l.posAt(off)
	return tmplerr.New(tmplerr.CodeParseFailed, l.file, p.Line, p.Col,
		l.snippet(p.Line), fmt.Sprintf(format, args...), nil)
}

func isIdentStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

// lex 扫描源码产生 Token 列表。
func (l *locator) lex() ([]Token, *tmplerr.Error) {
	src := l.src
	var toks []Token
	textStart := -1
	flushText := func(end int) {
		if textStart >= 0 && end > textStart {
			toks = append(toks, Token{Kind: TokText, Start: textStart, End: end, Raw: string(src[textStart:end])})
		}
		textStart = -1
	}
	i := 0
	for i < len(src) {
		if src[i] != '{' {
			if textStart < 0 {
				textStart = i
			}
			i++
			continue
		}
		// 透传 Go 原生模板动作 {{ ... }}
		if i+1 < len(src) && src[i+1] == '{' {
			j := strings.Index(string(src[i+2:]), "}}")
			if j < 0 {
				return nil, l.errAt(i, "未闭合的 {{ 模板动作")
			}
			end := i + 2 + j + 2
			if textStart < 0 {
				textStart = i
			}
			i = end
			continue
		}
		// {literal} ... {/literal}
		if hasPrefixAt(src, i, "{literal}") {
			flushText(i)
			contentStart := i + len("{literal}")
			const closeLit = "{/literal}"
			rel := strings.Index(string(src[contentStart:]), closeLit)
			if rel < 0 {
				return nil, l.errAt(i, "未闭合的 {literal} 标签")
			}
			contentEnd := contentStart + rel
			if contentEnd > contentStart {
				toks = append(toks, Token{Kind: TokText, Start: contentStart, End: contentEnd, Raw: string(src[contentStart:contentEnd])})
			}
			i = contentEnd + len(closeLit)
			continue
		}
		// {$...} 变量输出
		if i+1 < len(src) && src[i+1] == '$' {
			end, err := scanBraced(src, i+1, l)
			if err != nil {
				return nil, err
			}
			flushText(i)
			toks = append(toks, Token{Kind: TokVar, Start: i, End: end, Raw: string(src[i+1 : end-1])})
			i = end
			continue
		}
		// {/name} 闭合标签
		if i+1 < len(src) && src[i+1] == '/' {
			end := strings.IndexByte(string(src[i+2:]), '}')
			if end < 0 {
				return nil, l.errAt(i, "未闭合的闭合标签")
			}
			end = i + 2 + end
			inner := strings.TrimSpace(string(src[i+2 : end]))
			if inner == "" || !isIdentToken(inner) {
				return nil, l.errAt(i, "非法的闭合标签")
			}
			flushText(i)
			toks = append(toks, Token{Kind: TokEndTag, Start: i, End: end + 1, Raw: inner})
			i = end + 1
			continue
		}
		// {__CONTENT__} 占位符
		if hasPrefixAt(src, i, "{__CONTENT__}") {
			flushText(i)
			toks = append(toks, Token{Kind: TokContent, Start: i, End: i + len("{__CONTENT__}")})
			i += len("{__CONTENT__}")
			continue
		}
		// {tag ...}
		if i+1 < len(src) && isIdentStart(src[i+1]) {
			j := i + 1
			for j < len(src) && isIdentPart(src[j]) {
				j++
			}
			if tagWhitelist[string(src[i+1:j])] && (j >= len(src) || src[j] == ' ' || src[j] == '\t' ||
				src[j] == '\n' || src[j] == '\r' || src[j] == '}' || src[j] == '/') {
				end, err := scanBraced(src, i+1, l)
				if err != nil {
					return nil, err
				}
				flushText(i)
				toks = append(toks, Token{Kind: TokTag, Start: i, End: end, Raw: string(src[i+1 : end-1])})
				i = end
				continue
			}
		}
		// 其他 { 按普通文本处理（CSS/JS 大括号）
		if textStart < 0 {
			textStart = i
		}
		i++
	}
	flushText(len(src))
	toks = append(toks, Token{Kind: TokEOF, Start: len(src), End: len(src)})
	return toks, nil
}

func hasPrefixAt(src []byte, i int, prefix string) bool {
	if i+len(prefix) > len(src) {
		return false
	}
	return string(src[i:i+len(prefix)]) == prefix
}

func isIdentToken(s string) bool {
	if s == "" || !isIdentStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isIdentPart(s[i]) {
			return false
		}
	}
	return true
}

// scanBraced 从 start（'{' 之后）扫描到配对的 '}'，跳过引号内的内容。
// 返回 '}' 之后的位置。
func scanBraced(src []byte, start int, l *locator) (int, *tmplerr.Error) {
	var quote byte
	for i := start; i < len(src); i++ {
		b := src[i]
		if quote != 0 {
			if b == '\\' && i+1 < len(src) {
				i++
				continue
			}
			if b == quote {
				quote = 0
			}
			continue
		}
		switch b {
		case '"', '\'':
			quote = b
		case '}':
			return i + 1, nil
		case '{':
			return 0, l.errAt(i, "标签内不允许出现未转义的 {")
		}
	}
	return 0, l.errAt(start, "未闭合的标签或变量")
}
