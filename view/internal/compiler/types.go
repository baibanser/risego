// Package compiler 把解析后的模板 AST 展开并转译为 Go html/template 源码。
// 内部包，不对外暴露 API；错误统一为 *tmplerr.Error（带源文件行列）。
package compiler

import (
	"github.com/baibanser/risego/v2/view/internal/parser"
	"github.com/baibanser/risego/v2/view/internal/tmplerr"
)

// Template 是编译器的输入单元：一个已解析的模板文件。
type Template struct {
	// Name 是模板文件路径（fs 内相对路径），用于 include/继承解析与错误定位。
	Name string
	// Key 是去后缀注册名。
	Key string
	// Program 是解析后的 AST。
	Program *parser.Program
}

// ResolveFunc 按调用方传入的名称（支持去后缀/带后缀双模）查找模板。
type ResolveFunc func(name string) (*Template, bool)

// Options 是编译选项。
type Options struct {
	// MaxIncludeDepth include 展开深度上限（默认由调用方补齐）。
	MaxIncludeDepth int
	// MaxExtendDepth extend/layout 继承深度上限（默认由调用方补齐）。
	MaxExtendDepth int
	// Funcs 是用户注册模板函数名集合，用于条件表达式函数调用的编译期校验。
	Funcs map[string]any
}

// LinePos 描述产物行对应的源位置。
type LinePos struct {
	File string
	Line int
	Col  int
}

// Result 是编译产物。
type Result struct {
	// Src 是转译后的 Go 模板源码（逐行对应源文件，不落盘）。
	Src string
	// LineMap 以 1 为起点：LineMap[产物行] = 源位置；索引 0 为占位。
	LineMap []LinePos
	// Deps 是编译期解析过的依赖模板文件（include/extend/layout）。
	Deps []string
}

// ResolveLine 把产物行号映射回源位置。
func (r *Result) ResolveLine(line int) (LinePos, bool) {
	if r == nil || line <= 0 || line >= len(r.LineMap) {
		return LinePos{}, false
	}
	lp := r.LineMap[line]
	if lp.File == "" {
		return LinePos{}, false
	}
	return lp, true
}

// Compile 编译入口模板。resolve 负责定位 include/extend/layout 引用的模板，
// 可为 nil（此时任何依赖引用都按不存在处理）。
func Compile(entry *Template, resolve ResolveFunc, opt Options) (*Result, *tmplerr.Error) {
	c := newCompiler(entry, resolve, opt)
	nodes, err := c.expandEntry(entry)
	if err != nil {
		return nil, err
	}
	tr := &translator{c: c}
	if err := tr.run(nodes); err != nil {
		return nil, err
	}
	deps := make([]string, 0, len(c.seenDeps))
	for d := range c.seenDeps {
		deps = append(deps, d)
	}
	sortStrings(deps)
	return &Result{Src: tr.em.sb.String(), LineMap: tr.em.lineMap, Deps: deps}, nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
