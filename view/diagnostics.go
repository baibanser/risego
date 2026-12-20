package view

import (
	"errors"

	"github.com/baibanser/risego/v2/view/internal/tmplerr"
)

// ErrorLocation 是模板编译/展开错误的源定位信息（只读诊断 API）。
type ErrorLocation struct {
	File         string
	Line         int
	Col          int
	Snippet      string
	IncludedFrom []string
}

// Location 从错误链中提取模板错误定位（命中内部 *tmplerr.Error 时返回 true）。
// 定位信息只用于日志/开发排障，调用方 MUST NOT 放入生产响应 Meta（S17）。
func Location(err error) (ErrorLocation, bool) {
	if err == nil {
		return ErrorLocation{}, false
	}
	var te *tmplerr.Error
	if !errors.As(err, &te) {
		return ErrorLocation{}, false
	}
	loc := ErrorLocation{
		File:    te.File,
		Line:    te.Line,
		Col:     te.Col,
		Snippet: te.Snippet,
	}
	if len(te.IncludedFrom) > 0 {
		loc.IncludedFrom = append([]string(nil), te.IncludedFrom...)
	}
	return loc, true
}
