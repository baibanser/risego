package compiler

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/baibanser/risego/view/internal/parser"
	"github.com/baibanser/risego/view/internal/tmplerr"
)

type emitter struct {
	sb      strings.Builder
	lineMap []LinePos
	outLine int
	mapped  bool
}

func newEmitter() *emitter {
	return &emitter{lineMap: []LinePos{{}}, outLine: 1}
}

func (e *emitter) ensure() {
	for len(e.lineMap) <= e.outLine {
		e.lineMap = append(e.lineMap, LinePos{})
	}
}

func (e *emitter) mark(lp LinePos) {
	if e.mapped {
		return
	}
	e.ensure()
	e.lineMap[e.outLine] = lp
	e.mapped = true
}

// writeText 写原样文本，按换行推进源行与产物行映射。
func (e *emitter) writeText(pos parser.Pos, s string) {
	srcLine, srcCol := pos.Line, pos.Col
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			e.mark(LinePos{File: pos.File, Line: srcLine, Col: srcCol})
			e.sb.WriteByte('\n')
			e.outLine++
			e.mapped = false
			srcLine++
			srcCol = 1
			continue
		}
		e.mark(LinePos{File: pos.File, Line: srcLine, Col: srcCol})
		e.sb.WriteByte(s[i])
	}
}

// writeAction 写转译后的单行动作，不推进行号。
func (e *emitter) writeAction(pos parser.Pos, action string) {
	if action == "" {
		return
	}
	e.mark(LinePos{File: pos.File, Line: pos.Line, Col: pos.Col})
	e.sb.WriteString(action)
}

type translator struct {
	c  *compiler
	em *emitter
}

func (t *translator) run(nodes []xnode) *tmplerr.Error {
	t.em = newEmitter()
	// 保存数据根：Go 模板 range 会改变点号（.）指向，RiseGo 循环体内仍按 TP 语义
	// 以模板数据根访问变量（{$field} / name="field"）。同一模板内所有 include/
	// 继承展开节点共享该变量。
	t.em.sb.WriteString("{{ $__root := . }}")
	return t.nodes(nodes, map[string]string{})
}

func (t *translator) errNode(n xnode, pos parser.Pos, code, format string, args ...any) *tmplerr.Error {
	return t.c.errAt(pos, n.chain, code, format, args...)
}

func (t *translator) nodes(nodes []xnode, scope map[string]string) *tmplerr.Error {
	for _, n := range nodes {
		if err := t.node(n, scope); err != nil {
			return err
		}
	}
	return nil
}

func (t *translator) node(n xnode, scope map[string]string) *tmplerr.Error {
	switch {
	case n.text != nil:
		t.em.writeText(n.pos, n.text.Text)
		return nil
	case n.content != nil:
		// 未被布局替换的占位符渲染为空。
		return nil
	case n.v != nil:
		action, err := t.varAction(n, n.v, scope)
		if err != nil {
			return err
		}
		t.em.writeAction(n.pos, action)
		return nil
	case n.tag != nil:
		return t.tag(n, scope)
	}
	return nil
}

func (t *translator) varAction(n xnode, v *parser.VarNode, scope map[string]string) (string, *tmplerr.Error) {
	base := t.pathExpr(v.Path, scope)
	for _, f := range v.Filters {
		noArg := func(fn string) *tmplerr.Error {
			if f.HasArg {
				return t.errNode(n, f.Pos, tmplerr.CodeParseFailed, "过滤器 %s 不接受参数", f.Name)
			}
			base = "(" + fn + " " + base + ")"
			return nil
		}
		switch f.Name {
		case "default":
			if !f.HasArg {
				return "", t.errNode(n, f.Pos, tmplerr.CodeParseFailed, "过滤器 default 需要参数")
			}
			base = "(__rgDefault " + base + " " + strconv.Quote(f.Arg) + ")"
		case "upper":
			if err := noArg("__rgUpper"); err != nil {
				return "", err
			}
		case "lower":
			if err := noArg("__rgLower"); err != nil {
				return "", err
			}
		case "trim":
			if err := noArg("__rgTrim"); err != nil {
				return "", err
			}
		case "length":
			if err := noArg("__rgLength"); err != nil {
				return "", err
			}
		case "json":
			if err := noArg("__rgJSON"); err != nil {
				return "", err
			}
		case "date":
			if !f.HasArg {
				return "", t.errNode(n, f.Pos, tmplerr.CodeParseFailed, "过滤器 date 需要格式参数")
			}
			goLayout, ok := phpDateLayout(f.Arg)
			if !ok {
				return "", t.errNode(n, f.Pos, tmplerr.CodeParseFailed,
					"过滤器 date 的格式串只支持 PHP 子集 Y m d H i s：%q", f.Arg)
			}
			base = "(__rgDate " + base + " " + strconv.Quote(goLayout) + ")"
		case "number_format":
			dec := 0
			if f.HasArg {
				v, err := strconv.Atoi(strings.TrimSpace(f.Arg))
				if err != nil || v < 0 || v > 10 {
					return "", t.errNode(n, f.Pos, tmplerr.CodeParseFailed,
						"过滤器 number_format 的小数位数必须是 0..10 的整数：%q", f.Arg)
				}
				dec = v
			}
			base = "(__rgNumberFormat " + base + " " + strconv.Itoa(dec) + ")"
		default:
			return "", t.errNode(n, f.Pos, tmplerr.CodeParseFailed, "过滤器 %q 尚未支持", f.Name)
		}
	}
	return "{{ (__rgOut " + base + ") }}", nil
}

// phpDateLayout 把 PHP 日期格式子集（Y m d H i s）转换为 Go 时间格式串。
// 其他 ASCII 字母视为非法格式字符；非字母字面量原样保留。
func phpDateLayout(layout string) (string, bool) {
	if layout == "" {
		return "", false
	}
	repl := map[byte]string{
		'Y': "2006", 'm': "01", 'd': "02",
		'H': "15", 'i': "04", 's': "05",
	}
	var b strings.Builder
	for i := 0; i < len(layout); i++ {
		c := layout[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			g, ok := repl[c]
			if !ok {
				return "", false
			}
			b.WriteString(g)
			continue
		}
		b.WriteByte(c)
	}
	return b.String(), true
}

// pathExpr 编译数据/变量路径为运行时取值调用。
func (t *translator) pathExpr(segs []string, scope map[string]string) string {
	if len(segs) == 0 {
		return "(__rgValue $__root)"
	}
	if gv, ok := scope[segs[0]]; ok {
		rest := segs[1:]
		switch len(rest) {
		case 0:
			return "(__rgValue " + gv + ")"
		case 1:
			return "(__rgValue " + gv + " " + strconv.Quote(rest[0]) + ")"
		default:
			args := make([]string, 0, len(rest))
			for _, s := range rest {
				args = append(args, strconv.Quote(s))
			}
			return "(__rgDig " + gv + " " + strings.Join(args, " ") + ")"
		}
	}
	if len(segs) == 1 {
		return "(__rgValue $__root " + strconv.Quote(segs[0]) + ")"
	}
	args := make([]string, 0, len(segs))
	for _, s := range segs {
		args = append(args, strconv.Quote(s))
	}
	return "(__rgDig $__root " + strings.Join(args, " ") + ")"
}

// pathAttr 解析 name/file 等属性中的点路径。
func parsePathAttr(v string) ([]string, bool) {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "$") || strings.HasPrefix(v, ".") {
		return nil, false
	}
	segs := strings.Split(v, ".")
	for _, s := range segs {
		if s == "" || !isPathSegment(s) {
			return nil, false
		}
	}
	return segs, true
}

func isPathSegment(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		ok := (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
		if !ok {
			return false
		}
	}
	return true
}

func validIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		first := b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b == '_'
		part := first || b >= '0' && b <= '9'
		if i == 0 && !first {
			return false
		}
		if !part {
			return false
		}
	}
	return true
}

func cloneScope(scope map[string]string) map[string]string {
	out := make(map[string]string, len(scope)+2)
	for k, v := range scope {
		out[k] = v
	}
	return out
}

func (t *translator) tag(n xnode, scope map[string]string) *tmplerr.Error {
	tag := n.tag
	switch tag.Name {
	case "if":
		return t.tagIf(n, scope)
	case "present", "notpresent", "empty", "notempty":
		return t.tagPresent(n, scope)
	case "volist", "foreach":
		return t.tagLoop(n, scope)
	case "block":
		attr, ok := tag.Attr("name")
		if !ok || !validBlockName(strings.TrimSpace(attr.Value)) {
			return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{block} 缺少合法的 name 属性")
		}
		return t.nodes(n.children, scope)
	case "elseif", "else":
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{%s} 只能出现在 {if} 内", tag.Name)
	case "include", "extend", "layout":
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{%s} 指令未在编译期展开", tag.Name)
	default:
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "未知标签 {%s}", tag.Name)
	}
}

func (t *translator) conditionExpr(n xnode, attr parser.Attr, scope map[string]string) (string, *tmplerr.Error) {
	lines := t.c.lines[attr.Pos.File]
	expr, perr := parser.ParseCondition(attr.Pos.File, attr.Value, attr.Pos, lines)
	if perr != nil {
		return "", perr.WithChain(n.chain)
	}
	return t.compileBool(expr, scope, n)
}

func (t *translator) tagIf(n xnode, scope map[string]string) *tmplerr.Error {
	tag := n.tag
	condAttr, ok := tag.Attr("condition")
	if !ok || strings.TrimSpace(condAttr.Value) == "" {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{if} 缺少 condition 属性")
	}
	cond, err := t.conditionExpr(n, condAttr, scope)
	if err != nil {
		return err
	}
	t.em.writeAction(tag.Pos, "{{ if "+cond+" }}")
	seenElse := false
	for _, child := range n.children {
		if child.tag != nil && (child.tag.Name == "elseif" || child.tag.Name == "else") {
			if seenElse {
				return t.errNode(child, child.tag.Pos, tmplerr.CodeParseFailed, "{else} 之后不能再出现 {elseif}/{else}")
			}
			if child.tag.Name == "elseif" {
				ca, ok := child.tag.Attr("condition")
				if !ok || strings.TrimSpace(ca.Value) == "" {
					return t.errNode(child, child.tag.Pos, tmplerr.CodeParseFailed, "{elseif} 缺少 condition 属性")
				}
				c, err := t.conditionExpr(child, ca, scope)
				if err != nil {
					return err
				}
				t.em.writeAction(child.tag.Pos, "{{ else if "+c+" }}")
			} else {
				seenElse = true
				t.em.writeAction(child.tag.Pos, "{{ else }}")
			}
			continue
		}
		if err := t.node(child, scope); err != nil {
			return err
		}
	}
	pos := tag.EndPosition()
	t.em.writeAction(pos, "{{ end }}")
	return nil
}

func (t *translator) tagPresent(n xnode, scope map[string]string) *tmplerr.Error {
	tag := n.tag
	attr, ok := tag.Attr("name")
	if !ok || strings.TrimSpace(attr.Value) == "" {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{%s} 缺少 name 属性", tag.Name)
	}
	segs, ok := parsePathAttr(attr.Value)
	if !ok {
		return t.errNode(n, attr.Pos, tmplerr.CodeParseFailed, "{%s} 的 name 属性不是合法的数据路径", tag.Name)
	}
	base := t.pathExpr(segs, scope)
	var cond string
	switch tag.Name {
	case "present":
		cond = "(__rgPresent " + base + ")"
	case "notpresent":
		cond = "(__rgNot (__rgPresent " + base + "))"
	case "empty":
		cond = "(__rgEmpty " + base + ")"
	case "notempty":
		cond = "(__rgNot (__rgEmpty " + base + "))"
	}
	t.em.writeAction(tag.Pos, "{{ if "+cond+" }}")
	if err := t.nodes(n.children, scope); err != nil {
		return err
	}
	t.em.writeAction(tag.EndPosition(), "{{ end }}")
	return nil
}

func (t *translator) tagLoop(n xnode, scope map[string]string) *tmplerr.Error {
	tag := n.tag
	nameAttr, ok := tag.Attr("name")
	if !ok || strings.TrimSpace(nameAttr.Value) == "" {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{%s} 缺少 name 属性", tag.Name)
	}
	idKey := "id"
	if tag.Name == "foreach" {
		idKey = "item"
	}
	idAttr, ok := tag.Attr(idKey)
	if !ok || strings.TrimSpace(idAttr.Value) == "" {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{%s} 缺少 %s 属性", tag.Name, idKey)
	}
	itemName := strings.TrimSpace(idAttr.Value)
	if !validIdent(itemName) || strings.HasPrefix(itemName, "__") {
		return t.errNode(n, idAttr.Pos, tmplerr.CodeParseFailed, "%s 属性 %q 不是合法的变量名", idKey, itemName)
	}
	keyName := ""
	if ka, ok := tag.Attr("key"); ok {
		keyName = strings.TrimSpace(ka.Value)
		if !validIdent(keyName) || strings.HasPrefix(keyName, "__") {
			return t.errNode(n, ka.Pos, tmplerr.CodeParseFailed, "key 属性 %q 不是合法的变量名", keyName)
		}
		if keyName == itemName {
			return t.errNode(n, ka.Pos, tmplerr.CodeParseFailed, "key 与 %s 不能同名 %q", idKey, keyName)
		}
	}
	segs, ok := parsePathAttr(nameAttr.Value)
	if !ok {
		return t.errNode(n, nameAttr.Pos, tmplerr.CodeParseFailed, "{%s} 的 name 属性不是合法的数据路径", tag.Name)
	}
	base := t.pathExpr(segs, scope)
	scope2 := cloneScope(scope)
	scope2[itemName] = "$" + itemName
	open := "{{ $__col := " + base + " }}{{ range $__i, $__v := $__col }}{{ $" + itemName + " := $__v }}"
	if keyName != "" {
		scope2[keyName] = "$" + keyName
		open += "{{ $" + keyName + " := __rgKey $__col $__i $__v }}"
	}
	t.em.writeAction(tag.Pos, open)
	if err := t.nodes(n.children, scope2); err != nil {
		return err
	}
	t.em.writeAction(tag.EndPosition(), "{{ end }}")
	return nil
}

// ---- 受限表达式编译 ----

func (t *translator) compileBool(e parser.Expr, scope map[string]string, n xnode) (string, *tmplerr.Error) {
	switch x := e.(type) {
	case *parser.UnaryExpr:
		if x.Op == "!" {
			inner, err := t.compileBool(x.X, scope, n)
			if err != nil {
				return "", err
			}
			return "(__rgNot " + inner + ")", nil
		}
		return "", t.errNode(n, x.Pos, tmplerr.CodeParseFailed, "未知一元运算符 %q", x.Op)
	case *parser.BinaryExpr:
		switch x.Op {
		case "&&", "||":
			l, err := t.compileBool(x.L, scope, n)
			if err != nil {
				return "", err
			}
			r, err := t.compileBool(x.R, scope, n)
			if err != nil {
				return "", err
			}
			fn := "__rgAnd"
			if x.Op == "||" {
				fn = "__rgOr"
			}
			return "(" + fn + " " + l + " " + r + ")", nil
		case "==", "!=", ">", "<", ">=", "<=":
			return t.compileCompare(x, scope, n)
		default:
			return "", t.errNode(n, x.Pos, tmplerr.CodeParseFailed, "未知二元运算符 %q", x.Op)
		}
	default:
		raw, err := t.compileRaw(e, scope, n)
		if err != nil {
			return "", err
		}
		return "(__rgTruthy " + raw + ")", nil
	}
}

func isNumLiteral(e parser.Expr) bool {
	lit, ok := e.(*parser.LiteralExpr)
	if !ok {
		return false
	}
	switch lit.Value.(type) {
	case int64, float64:
		return true
	}
	return false
}

func isStrLiteral(e parser.Expr) bool {
	lit, ok := e.(*parser.LiteralExpr)
	if !ok {
		return false
	}
	_, ok = lit.Value.(string)
	return ok
}

func (t *translator) compileCompare(x *parser.BinaryExpr, scope map[string]string, n xnode) (string, *tmplerr.Error) {
	left, err := t.compileRaw(x.L, scope, n)
	if err != nil {
		return "", err
	}
	right, err := t.compileRaw(x.R, scope, n)
	if err != nil {
		return "", err
	}
	switch {
	case isNumLiteral(x.L) || isNumLiteral(x.R):
		if !isNumLiteral(x.L) {
			left = "(__rgNum " + left + ")"
		}
		if !isNumLiteral(x.R) {
			right = "(__rgNum " + right + ")"
		}
	case isStrLiteral(x.L) || isStrLiteral(x.R):
		if !isStrLiteral(x.L) {
			left = "(__rgStr " + left + ")"
		}
		if !isStrLiteral(x.R) {
			right = "(__rgStr " + right + ")"
		}
	}
	fn := map[string]string{
		"==": "__rgEq", "!=": "__rgNe", ">": "__rgGt",
		"<": "__rgLt", ">=": "__rgGe", "<=": "__rgLe",
	}[x.Op]
	return "(" + fn + " " + left + " " + right + ")", nil
}

func (t *translator) compileRaw(e parser.Expr, scope map[string]string, n xnode) (string, *tmplerr.Error) {
	switch x := e.(type) {
	case *parser.LiteralExpr:
		switch v := x.Value.(type) {
		case string:
			return strconv.Quote(v), nil
		case int64:
			return strconv.FormatInt(v, 10), nil
		case float64:
			return strconv.FormatFloat(v, 'g', -1, 64), nil
		case bool:
			if v {
				return "true", nil
			}
			return "false", nil
		case nil:
			return "nil", nil
		default:
			return "", t.errNode(n, x.Pos, tmplerr.CodeParseFailed, "不支持的表达式字面量")
		}
	case *parser.VarExpr:
		return t.pathExpr(x.Path, scope), nil
	case *parser.CallExpr:
		if strings.HasPrefix(x.Name, "__rg") {
			return "", t.errNode(n, x.Pos, tmplerr.CodeParseFailed, "模板表达式不能直接调用内部函数 %q", x.Name)
		}
		if !validIdent(x.Name) {
			return "", t.errNode(n, x.Pos, tmplerr.CodeParseFailed, "非法的函数名 %q", x.Name)
		}
		if _, ok := t.c.opt.Funcs[x.Name]; !ok {
			return "", t.errNode(n, x.Pos, tmplerr.CodeParseFailed, "表达式调用了未注册的函数 %q", x.Name)
		}
		args := make([]string, 0, len(x.Args))
		for _, a := range x.Args {
			s, err := t.compileRaw(a, scope, n)
			if err != nil {
				return "", err
			}
			args = append(args, s)
		}
		if len(args) == 0 {
			return "(" + x.Name + ")", nil
		}
		return "(" + x.Name + " " + strings.Join(args, " ") + ")", nil
	case *parser.UnaryExpr, *parser.BinaryExpr:
		return t.compileBool(e, scope, n)
	default:
		return "", t.errNode(n, parser.Pos{}, tmplerr.CodeParseFailed, "不支持的表达式节点 %s", fmt.Sprintf("%T", e))
	}
}
