package compiler

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2/view/internal/parser"
	"github.com/baibanser/risego/v2/view/internal/tmplerr"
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
	c   *compiler
	em  *emitter
	seq int
}

func (t *translator) newVar(prefix string) string {
	t.seq++
	return "$__" + prefix + strconv.Itoa(t.seq)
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
	if n.includeBind != nil {
		scope2, err := t.includeScope(n, scope)
		if err != nil {
			return err
		}
		return t.nodes(n.children, scope2)
	}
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
	case "switch":
		return t.tagSwitch(n, scope)
	case "compare":
		return t.tagCompare(n, scope)
	case "range", "in", "notin", "between", "notbetween":
		return t.tagRange(n, scope)
	case "case", "default":
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{%s} 只能出现在 {switch} 内", tag.Name)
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
	var keyAttr parser.Attr
	if ka, ok := tag.Attr("key"); ok {
		keyAttr = ka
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

	// foreach 保持既有 L1 语义，不解释 volist 专属属性。
	if tag.Name == "foreach" {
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

	// volist 属性：offset/length/mod/empty（ADR-076）。
	offset, hasOffset, err := t.loopIntAttr(n, tag, "offset", false)
	if err != nil {
		return err
	}
	length, hasLength, err := t.loopIntAttr(n, tag, "length", false)
	if err != nil {
		return err
	}
	modN, hasMod, err := t.loopIntAttr(n, tag, "mod", true)
	if err != nil {
		return err
	}
	if hasMod {
		if itemName == "mod" || keyName == "mod" {
			return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "mod 属性不能与 id/key 同名 %q", "mod")
		}
	}
	emptyAttr, hasEmpty := tag.Attr("empty")
	useEntries := hasOffset || hasLength || hasMod

	scope2 := cloneScope(scope)
	scope2[itemName] = "$" + itemName

	colVar := t.newVar("col")
	if keyName != "" {
		scope2[keyName] = "$" + keyName
	}
	if !useEntries {
		if hasEmpty {
			t.em.writeAction(tag.Pos, "{{ "+colVar+" := "+base+" }}{{ if __rgEmpty "+colVar+" }}")
			t.em.writeText(emptyAttr.Pos, emptyAttr.Value)
			t.em.writeAction(emptyAttr.Pos, "{{ else }}")
		}
		if hasEmpty {
			t.em.writeAction(tag.Pos, "{{ range $__i, $__v := "+colVar+" }}{{ $"+itemName+" := $__v }}")
		} else {
			t.em.writeAction(tag.Pos, "{{ "+colVar+" := "+base+" }}{{ range $__i, $__v := "+colVar+" }}{{ $"+itemName+" := $__v }}")
		}
		if keyName != "" {
			t.em.writeAction(keyAttr.Pos, "{{ $"+keyName+" := __rgKey "+colVar+" $__i $__v }}")
		}
	} else {
		entsVar := t.newVar("ents")
		lenArg := "-1"
		if hasLength {
			lenArg = strconv.Itoa(length)
		}
		t.em.writeAction(tag.Pos, "{{ "+colVar+" := "+base+" }}{{ "+entsVar+" := __rgWindow "+colVar+" "+strconv.Itoa(offset)+" "+lenArg+" }}")
		if hasEmpty {
			t.em.writeAction(tag.Pos, "{{ if __rgEmpty "+entsVar+" }}")
			t.em.writeText(emptyAttr.Pos, emptyAttr.Value)
			t.em.writeAction(emptyAttr.Pos, "{{ else }}")
		}
		t.em.writeAction(tag.Pos, "{{ range $__i, $__e := "+entsVar+" }}{{ $"+itemName+" := $__e.Value }}")
		if keyName != "" {
			t.em.writeAction(keyAttr.Pos, "{{ $"+keyName+" := $__e.Key }}")
		}
		if hasMod {
			modVar := t.newVar("mod")
			scope2["mod"] = modVar
			t.em.writeAction(tag.Pos, "{{ "+modVar+" := __rgMod $__i "+strconv.Itoa(modN)+" }}")
		}
	}
	if err := t.nodes(n.children, scope2); err != nil {
		return err
	}
	t.em.writeAction(tag.EndPosition(), "{{ end }}")
	if useEntries && hasEmpty {
		t.em.writeAction(tag.EndPosition(), "{{ end }}")
	}
	if !useEntries && hasEmpty {
		t.em.writeAction(tag.EndPosition(), "{{ end }}")
	}
	return nil
}

// loopIntAttr 解析 volist 的整数属性；positive=true 时要求 >0，否则要求 >=0。
func (t *translator) loopIntAttr(n xnode, tag *parser.TagNode, name string, positive bool) (int, bool, *tmplerr.Error) {
	a, ok := tag.Attr(name)
	if !ok {
		return 0, false, nil
	}
	raw := strings.TrimSpace(a.Value)
	v, err := strconv.Atoi(raw)
	if err != nil || (positive && v <= 0) || (!positive && v < 0) {
		if positive {
			return 0, false, t.errNode(n, a.Pos, tmplerr.CodeParseFailed, "{volist} 的 %s 属性必须是正整数：%q", name, a.Value)
		}
		return 0, false, t.errNode(n, a.Pos, tmplerr.CodeParseFailed, "{volist} 的 %s 属性必须是非负整数：%q", name, a.Value)
	}
	return v, true, nil
}

func (t *translator) includeScope(n xnode, scope map[string]string) (map[string]string, *tmplerr.Error) {
	b := n.includeBind
	raw := b.rawValue
	trimmed := strings.TrimSpace(raw)
	var expr string
	if strings.HasPrefix(trimmed, "$") {
		segs, ok := parsePathAttr(strings.TrimPrefix(trimmed, "$"))
		if !ok {
			return nil, t.errNode(n, b.valuePos, tmplerr.CodeParseFailed,
				"{include} 的 value 不是合法的变量路径 %q", raw)
		}
		expr = t.pathExpr(segs, scope)
	} else {
		expr = strconv.Quote(raw)
	}
	out := cloneScope(scope)
	out[b.name] = expr
	return out, nil
}

// l2ValueExpr 编译 L2 标签的值属性：$path 为数据路径，其余为字面量字符串；拒绝 : 动态表达式。
func (t *translator) l2ValueExpr(n xnode, a parser.Attr, scope map[string]string) (string, *tmplerr.Error) {
	raw := a.Value
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, ":") {
		return "", t.errNode(n, a.Pos, tmplerr.CodeParseFailed, "属性值的动态表达式 %q 不受支持", raw)
	}
	if strings.HasPrefix(trimmed, "$") {
		segs, ok := parsePathAttr(strings.TrimPrefix(trimmed, "$"))
		if !ok {
			return "", t.errNode(n, a.Pos, tmplerr.CodeParseFailed, "属性值不是合法的变量路径 %q", raw)
		}
		return t.pathExpr(segs, scope), nil
	}
	return strconv.Quote(raw), nil
}

func (t *translator) tagCompare(n xnode, scope map[string]string) *tmplerr.Error {
	tag := n.tag
	nameAttr, ok := tag.Attr("name")
	if !ok || strings.TrimSpace(nameAttr.Value) == "" {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{compare} 缺少 name 属性")
	}
	segs, ok := parsePathAttr(nameAttr.Value)
	if !ok {
		return t.errNode(n, nameAttr.Pos, tmplerr.CodeParseFailed, "{compare} 的 name 属性不是合法的数据路径")
	}
	valueAttr, ok := tag.Attr("value")
	if !ok {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{compare} 缺少 value 属性")
	}
	typ, typPos := "eq", tag.Pos
	if ta, ok := tag.Attr("type"); ok {
		typPos = ta.Pos
		typ = strings.TrimSpace(ta.Value)
		if typ == "" {
			return t.errNode(n, ta.Pos, tmplerr.CodeParseFailed, "{compare} 的 type 属性不能为空")
		}
	}
	var fn string
	switch typ {
	case "eq", "equal":
		fn = "__rgEq"
	case "neq", "notequal":
		fn = "__rgNe"
	case "gt":
		fn = "__rgGt"
	case "egt":
		fn = "__rgGe"
	case "lt":
		fn = "__rgLt"
	case "elt":
		fn = "__rgLe"
	default:
		return t.errNode(n, typPos, tmplerr.CodeParseFailed, "{compare} 的 type 仅支持 eq|neq|gt|egt|lt|elt|equal|notequal，得到 %q", typ)
	}
	rhs, err := t.l2ValueExpr(n, valueAttr, scope)
	if err != nil {
		return err
	}
	lhs := t.pathExpr(segs, scope)
	t.em.writeAction(tag.Pos, "{{ if ("+fn+" "+lhs+" "+rhs+") }}")
	if err := t.nodes(n.children, scope); err != nil {
		return err
	}
	t.em.writeAction(tag.EndPosition(), "{{ end }}")
	return nil
}

func (t *translator) tagRange(n xnode, scope map[string]string) *tmplerr.Error {
	tag := n.tag
	fixed := ""
	switch tag.Name {
	case "in":
		fixed = "in"
	case "notin":
		fixed = "notin"
	case "between":
		fixed = "between"
	case "notbetween":
		fixed = "notbetween"
	case "range":
		fixed = "in"
	}
	typ, typPos := fixed, tag.Pos
	if ta, ok := tag.Attr("type"); ok {
		typPos = ta.Pos
		v := strings.TrimSpace(ta.Value)
		if v == "" {
			return t.errNode(n, ta.Pos, tmplerr.CodeParseFailed, "{%s} 的 type 属性不能为空", tag.Name)
		}
		if tag.Name != "range" && v != fixed {
			return t.errNode(n, ta.Pos, tmplerr.CodeParseFailed, "{%s} 的 type 仅支持 %s，得到 %q", tag.Name, fixed, v)
		}
		typ = v
	}
	var fn string
	switch typ {
	case "in":
		fn = "__rgIn"
	case "notin":
		fn = "__rgNotIn"
	case "between":
		fn = "__rgBetween"
	case "notbetween":
		fn = "__rgNotBetween"
	default:
		return t.errNode(n, typPos, tmplerr.CodeParseFailed, "{%s} 的 type 仅支持 in|notin|between|notbetween，得到 %q", tag.Name, typ)
	}
	nameAttr, ok := tag.Attr("name")
	if !ok || strings.TrimSpace(nameAttr.Value) == "" {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{%s} 缺少 name 属性", tag.Name)
	}
	segs, ok := parsePathAttr(nameAttr.Value)
	if !ok {
		return t.errNode(n, nameAttr.Pos, tmplerr.CodeParseFailed, "{%s} 的 name 属性不是合法的数据路径", tag.Name)
	}
	valueAttr, ok := tag.Attr("value")
	if !ok {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{%s} 缺少 value 属性", tag.Name)
	}
	trimmedVal := strings.TrimSpace(valueAttr.Value)
	if !strings.HasPrefix(trimmedVal, "$") && !strings.HasPrefix(trimmedVal, ":") {
		if trimmedVal == "" {
			return t.errNode(n, valueAttr.Pos, tmplerr.CodeParseFailed, "{%s} 的 value 属性不能为空", tag.Name)
		}
		parts := strings.Split(valueAttr.Value, ",")
		if typ == "between" || typ == "notbetween" {
			if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
				return t.errNode(n, valueAttr.Pos, tmplerr.CodeParseFailed,
					"{%s} 的 value 必须是两个逗号分隔边界：%q", tag.Name, valueAttr.Value)
			}
		} else {
			for _, part := range parts {
				if strings.TrimSpace(part) == "" {
					return t.errNode(n, valueAttr.Pos, tmplerr.CodeParseFailed,
						"{%s} 的 value 含空列表项：%q", tag.Name, valueAttr.Value)
				}
			}
		}
	}
	rhs, err := t.l2ValueExpr(n, valueAttr, scope)
	if err != nil {
		return err
	}
	lhs := t.pathExpr(segs, scope)
	t.em.writeAction(tag.Pos, "{{ if ("+fn+" "+lhs+" "+rhs+") }}")
	if err := t.nodes(n.children, scope); err != nil {
		return err
	}
	t.em.writeAction(tag.EndPosition(), "{{ end }}")
	return nil
}

func (t *translator) tagSwitch(n xnode, scope map[string]string) *tmplerr.Error {
	tag := n.tag
	nameAttr, ok := tag.Attr("name")
	if !ok || strings.TrimSpace(nameAttr.Value) == "" {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{switch} 缺少 name 属性")
	}
	segs, ok := parsePathAttr(nameAttr.Value)
	if !ok {
		return t.errNode(n, nameAttr.Pos, tmplerr.CodeParseFailed, "{switch} 的 name 属性不是合法的数据路径")
	}
	swExpr := t.pathExpr(segs, scope)

	type branch struct {
		tag     *parser.TagNode
		content []xnode
	}
	var pre []xnode
	var branches []branch
	for _, child := range n.children {
		if child.tag != nil && (child.tag.Name == "case" || child.tag.Name == "default") {
			branches = append(branches, branch{tag: child.tag})
			continue
		}
		if len(branches) == 0 {
			pre = append(pre, child)
			continue
		}
		branches[len(branches)-1].content = append(branches[len(branches)-1].content, child)
	}
	if len(branches) == 0 {
		return t.errNode(n, tag.Pos, tmplerr.CodeParseFailed, "{switch} 至少需要一个 {case} 或 {default}")
	}
	if err := t.nodes(pre, scope); err != nil {
		return err
	}
	swVar := t.newVar("sw")
	t.em.writeAction(tag.Pos, "{{ "+swVar+" := "+swExpr+" }}")
	seenCase, seenDefault, opened := false, false, false
	for _, b := range branches {
		if b.tag.Name == "default" {
			if seenDefault {
				return t.errNode(n, b.tag.Pos, tmplerr.CodeParseFailed, "{switch} 只能包含一个 {default}")
			}
			if seenCase {
				t.em.writeAction(b.tag.Pos, "{{ else }}")
			} else {
				t.em.writeAction(b.tag.Pos, "{{ if true }}")
			}
			seenDefault = true
			opened = true
		} else {
			if seenDefault {
				return t.errNode(n, b.tag.Pos, tmplerr.CodeParseFailed, "{default} 之后不能再出现 {case}")
			}
			va, ok := b.tag.Attr("value")
			if !ok || strings.TrimSpace(va.Value) == "" {
				return t.errNode(n, b.tag.Pos, tmplerr.CodeParseFailed, "{case} 缺少 value 属性")
			}
			trimmed := strings.TrimSpace(va.Value)
			var conds []string
			if strings.HasPrefix(trimmed, ":") {
				return t.errNode(n, va.Pos, tmplerr.CodeParseFailed, "{case} 的 value 动态表达式 %q 不受支持", va.Value)
			}
			if strings.HasPrefix(trimmed, "$") {
				ps, ok := parsePathAttr(strings.TrimPrefix(trimmed, "$"))
				if !ok {
					return t.errNode(n, va.Pos, tmplerr.CodeParseFailed, "{case} 的 value 不是合法的变量路径 %q", va.Value)
				}
				conds = append(conds, "(__rgEq "+swVar+" "+t.pathExpr(ps, scope)+")")
			} else {
				for _, part := range strings.Split(va.Value, "|") {
					pv := strings.TrimSpace(part)
					if pv == "" {
						return t.errNode(n, va.Pos, tmplerr.CodeParseFailed, "{case} 的 value 含空分支 %q", va.Value)
					}
					conds = append(conds, "(__rgEq "+swVar+" "+strconv.Quote(pv)+")")
				}
			}
			cond := conds[0]
			for _, c := range conds[1:] {
				cond = "(__rgOr " + cond + " " + c + ")"
			}
			if !seenCase {
				t.em.writeAction(b.tag.Pos, "{{ if "+cond+" }}")
				seenCase = true
				opened = true
			} else {
				t.em.writeAction(b.tag.Pos, "{{ else if "+cond+" }}")
			}
		}
		if err := t.nodes(b.content, scope); err != nil {
			return err
		}
	}
	if opened {
		t.em.writeAction(tag.EndPosition(), "{{ end }}")
	}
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
