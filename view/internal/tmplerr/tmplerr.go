// Package tmplerr 承载模板编译期的错误码与可定位错误结构（内部使用）。
// 对外仍由 view 包统一转换为 *errs.Error，定位信息只经 cause 携带，不进 Meta。
package tmplerr

import (
	"fmt"
	"strings"
)

// 模板错误码（与 docs/06 登记一致）。
const (
	CodeNotFound       = "view.not_found"
	CodeConfigInvalid  = "view.config_invalid"
	CodeParseFailed    = "view.parse_failed"
	CodeRenderFailed   = "view.render_failed"
	CodeMissingKey     = "view.missing_key"
	CodeCycle          = "view.cycle"
	CodeDepthExceeded  = "view.depth_exceeded"
	CodeTooLarge       = "view.too_large"
	CodeUnknownBlock   = "view.unknown_block"
	CodeDuplicateBlock = "view.duplicate_block"
	CodeAmbiguousName  = "view.ambiguous_name"
	CodeFuncInvalid    = "view.func_invalid"
	CodeExprType       = "view.expr_type"
	CodeFilterType     = "view.filter_type"
)

// Error 是模板内部的带定位错误；Error() 输出开发排障格式（逻辑上等同于设计稿 §11.2）。
type Error struct {
	Code         string
	File         string
	Line         int
	Col          int
	Snippet      string
	IncludedFrom []string
	Err          error
	detail       string
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("Template Error\n\n")
	if e.File != "" {
		fmt.Fprintf(&b, "File:   %s\n", e.File)
	}
	if e.Line > 0 {
		fmt.Fprintf(&b, "Line:   %d\n", e.Line)
	}
	if e.Col > 0 {
		fmt.Fprintf(&b, "Column: %d\n", e.Col)
	}
	if e.detail != "" {
		fmt.Fprintf(&b, "\nError:  %s\n", e.detail)
	}
	if e.Err != nil && e.Err.Error() != e.detail {
		fmt.Fprintf(&b, "Cause:  %v\n", e.Err)
	}
	if e.Snippet != "" {
		b.WriteString("\nTemplate:\n")
		b.WriteString(e.Snippet)
		b.WriteString("\n")
	}
	if len(e.IncludedFrom) > 0 {
		b.WriteString("\nIncluded from:\n")
		for _, p := range e.IncludedFrom {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (e *Error) Unwrap() error { return e.Err }

// New 构造内部带定位错误。detail 面向日志/开发错误页，不进入生产响应。
func New(code, file string, line, col int, snippet, detail string, cause error) *Error {
	return &Error{
		Code:    code,
		File:    file,
		Line:    line,
		Col:     col,
		Snippet: snippet,
		Err:     cause,
		detail:  detail,
	}
}

// WithChain 返回附带 include/继承调用链的副本。
func (e *Error) WithChain(chain []string) *Error {
	if len(chain) == 0 {
		return e
	}
	c := *e
	c.IncludedFrom = append(append([]string(nil), chain...), e.IncludedFrom...)
	return &c
}

// Snippet 截取错误行前后各 2 行，生成带行号的源码片段。
func Snippet(lines []string, line int) string {
	if line <= 0 || len(lines) == 0 {
		return ""
	}
	start := line - 2
	if start < 1 {
		start = 1
	}
	end := line + 2
	if end > len(lines) {
		end = len(lines)
	}
	if start > end {
		return ""
	}
	var b strings.Builder
	for n := start; n <= end; n++ {
		mark := " "
		if n == line {
			mark = ">"
		}
		fmt.Fprintf(&b, "%s %4d | %s", mark, n, lines[n-1])
		if n < end {
			b.WriteString("\n")
		}
	}
	return b.String()
}
