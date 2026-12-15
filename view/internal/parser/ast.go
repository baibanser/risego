// Package parser 实现 RiseGo 页面模板的受限语法解析（内部包，不对外暴露 API）。
package parser

// Pos 是源文件中的位置（行列均从 1 开始）。
type Pos struct {
	File string
	Line int
	Col  int
}

// Node 是 AST 节点。
type Node interface {
	Position() Pos
}

// Program 是一个模板文件的解析结果。
type Program struct {
	File  string
	Lines []string
	Nodes []Node
}

// TextNode 原样输出的文本（包含透传的 {{ ... }} 与 literal 内容）。
type TextNode struct {
	Pos  Pos
	Text string
}

func (n *TextNode) Position() Pos { return n.Pos }

// Filter 是变量输出后的过滤器（M2/M3 仅 default）。
type Filter struct {
	Pos    Pos
	Name   string
	Arg    string
	HasArg bool
}

// VarNode 是 {$path|filter="arg"} 变量输出。
type VarNode struct {
	Pos     Pos
	Path    []string
	Filters []Filter
}

func (n *VarNode) Position() Pos { return n.Pos }

// Attr 是标签属性。
type Attr struct {
	Name  string
	Value string
	Pos   Pos // 属性值起始位置
}

// TagNode 是标签节点；块级标签（if/volist/foreach/block 等）带 Body。
type TagNode struct {
	Pos       Pos
	PosOffset int
	Name      string
	Attrs     []Attr
	SelfClose bool
	Body      []Node
	End       Pos
}

func (n *TagNode) Position() Pos { return n.Pos }

// EndPosition 返回闭合标签位置；未闭合时为开放位置。
func (n *TagNode) EndPosition() Pos {
	if n.End.Line > 0 {
		return n.End
	}
	return n.Pos
}

// Attr 按名称查找属性。
func (n *TagNode) Attr(name string) (Attr, bool) {
	for _, a := range n.Attrs {
		if a.Name == name {
			return a, true
		}
	}
	return Attr{}, false
}

// ContentNode 是 {__CONTENT__} 占位符（layout 展开时替换）。
type ContentNode struct {
	Pos Pos
}

func (n *ContentNode) Position() Pos { return n.Pos }

// Expr 是条件标签中的受限表达式。
type Expr interface {
	Position() Pos
}

// LiteralExpr 是字符串/数字/布尔/nil 字面量。
type LiteralExpr struct {
	Pos   Pos
	Value any
}

func (e *LiteralExpr) Position() Pos { return e.Pos }

// VarExpr 是 $a.b 形式的变量引用。
type VarExpr struct {
	Pos  Pos
	Path []string
}

func (e *VarExpr) Position() Pos { return e.Pos }

// UnaryExpr 是 ! 一元运算。
type UnaryExpr struct {
	Pos Pos
	Op  string
	X   Expr
}

func (e *UnaryExpr) Position() Pos { return e.Pos }

// BinaryExpr 是 &&/||/比较 二元运算。
type BinaryExpr struct {
	Pos Pos
	Op  string
	L   Expr
	R   Expr
}

func (e *BinaryExpr) Position() Pos { return e.Pos }

// CallExpr 是注册表中的函数调用。
type CallExpr struct {
	Pos  Pos
	Name string
	Args []Expr
}

func (e *CallExpr) Position() Pos { return e.Pos }
