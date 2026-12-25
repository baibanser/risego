package database

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// renderCtx 单条最终 SQL 的共享渲染上下文（R-13）：
// 所有嵌套子查询/CTE/UNION 都写入同一个 Builder、同一占位符序号与参数切片，
// 从而保证占位符按最终 SQL 文本顺序连续编号，禁止先渲染子 SQL 再拼接。
type renderCtx struct {
	sb   strings.Builder
	ph   *phState
	args []any
}

func newRenderCtx(generic bool) *renderCtx {
	return &renderCtx{ph: &phState{generic: generic}}
}

// bind 分配下一个占位符并同步追加参数。
func (r *renderCtx) bind(v any) string {
	p := r.ph.next()
	r.args = append(r.args, v)
	return p
}

func (b *QueryBuilder) buildSelect(generic bool) (string, []any, error) {
	if b.err != nil {
		return "", nil, b.err
	}
	if err := b.validateLockExecution(); err != nil {
		return "", nil, err
	}
	// 复用旧实现的容量预留：外层 SQL 初始 256B、参数切片按顶层条件数预分配，
	// 避免热路径 strings.Builder/args 多次扩容（基准门禁）。嵌套渲染共享同一上下文。
	var r renderCtx
	var ph phState
	ph.generic = generic
	r.ph = &ph
	r.sb.Grow(256)
	capHint := len(b.conds)*2 + len(b.scopes)
	r.args = make([]any, 0, capHint)
	if err := b.renderSelect(&r, false); err != nil {
		return "", nil, err
	}
	return r.sb.String(), r.args, nil
}

func queryLimitRequiredErr() error {
	return errs.NewError("invalid_argument",
		"database: 读查询必须显式声明 Limit/Page/NoLimit（严格范围模式；显式不限制请调用 NoLimit()）")
}

// renderSelect 渲染一条 SELECT（可带 CTE）到共享上下文。
// embedded=true 表示嵌入子查询/CTE/UNION 分支：必须显式声明行数范围，不注入默认 LIMIT 0。
func (b *QueryBuilder) renderSelect(r *renderCtx, embedded bool) error {
	if b.err != nil {
		return b.err
	}
	if len(b.ctes) > 0 {
		r.sb.WriteString("WITH ")
		for i, c := range b.ctes {
			if i > 0 {
				r.sb.WriteString(", ")
			}
			r.sb.WriteString(c.quoted)
			r.sb.WriteString(" AS (")
			if err := c.query.renderSelect(r, true); err != nil {
				return err
			}
			r.sb.WriteString(")")
		}
		r.sb.WriteString(" ")
	}
	tbl, err := b.quoteTable()
	if err != nil {
		return err
	}
	r.sb.WriteString("SELECT ")
	if b.distinct {
		if len(b.distinctOn) > 0 {
			r.sb.WriteString("DISTINCT ON (")
			for i, c := range b.distinctOn {
				if i > 0 {
					r.sb.WriteString(", ")
				}
				r.sb.WriteString(c)
			}
			r.sb.WriteString(") ")
		} else {
			r.sb.WriteString("DISTINCT ")
		}
	}
	if len(b.selects) > 0 {
		for i, it := range b.selects {
			if i > 0 {
				r.sb.WriteString(", ")
			}
			r.sb.WriteString(it.text)
		}
	} else {
		r.sb.WriteString("*")
	}
	r.sb.WriteString(" FROM ")
	r.sb.WriteString(tbl)
	if b.alias != "" {
		aq, err := quote(b.alias)
		if err != nil {
			return err
		}
		r.sb.WriteString(" AS ")
		r.sb.WriteString(aq)
	}
	for _, j := range b.joins {
		r.sb.WriteString(" ")
		r.sb.WriteString(j)
	}
	if len(b.conds) > 0 || len(b.scopes) > 0 {
		r.sb.WriteString(" WHERE ")
		if err := b.renderWhere(r); err != nil {
			return err
		}
	}
	if len(b.groups) > 0 {
		r.sb.WriteString(" GROUP BY ")
		for i, g := range b.groups {
			if i > 0 {
				r.sb.WriteString(", ")
			}
			r.sb.WriteString(g)
		}
	}
	if len(b.havings) > 0 {
		r.sb.WriteString(" HAVING ")
		if err := b.renderConds(r, b.havings); err != nil {
			return err
		}
	}
	if len(b.orders) > 0 {
		r.sb.WriteString(" ORDER BY ")
		for i, o := range b.orders {
			if i > 0 {
				r.sb.WriteString(", ")
			}
			r.sb.WriteString(o)
		}
	}
	switch {
	case b.page > 0:
		r.sb.WriteString(" LIMIT ")
		r.sb.WriteString(strconv.Itoa(b.perPage))
		r.sb.WriteString(" OFFSET ")
		r.sb.WriteString(strconv.Itoa((b.page - 1) * b.perPage))
	case b.hasLimit && b.limit > 0:
		r.sb.WriteString(" LIMIT ")
		r.sb.WriteString(strconv.Itoa(b.limit))
	case b.noLimit:
		// 无 LIMIT 子句
	default:
		if embedded {
			return errs.NewError("invalid_argument",
				"database: 嵌入子查询必须显式声明 Limit/Page/NoLimit（避免默认 LIMIT 0 静默空集）")
		}
		if !b.allowMissingRange {
			return queryLimitRequiredErr()
		}
		r.sb.WriteString(" LIMIT 0") // 显式兼容逃生口：1.x 默认安全空集（ADR-086）
	}
	if b.lockClause != "" {
		r.sb.WriteString(" " + b.lockClause)
	}
	return nil
}

func (b *QueryBuilder) renderConds(r *renderCtx, conds []cond) error {
	for i := range conds {
		if i > 0 {
			r.sb.WriteString(" ")
			r.sb.WriteString(conds[i].conn)
			r.sb.WriteString(" ")
		}
		if err := b.renderCond(r, conds[i]); err != nil {
			return err
		}
	}
	return nil
}

// renderCond 渲染单条件到共享上下文；未知条件类型返回错误，绝不静默输出空条件。
func (b *QueryBuilder) renderCond(r *renderCtx, c cond) error {
	switch c.kind {
	case condCmp:
		r.sb.WriteByte('(')
		r.sb.WriteString(c.col)
		r.sb.WriteByte(' ')
		r.sb.WriteString(c.op)
		r.sb.WriteByte(' ')
		r.sb.WriteString(r.bind(c.val))
		r.sb.WriteByte(')')
	case condNull:
		r.sb.WriteByte('(')
		r.sb.WriteString(c.col)
		r.sb.WriteByte(' ')
		r.sb.WriteString(c.op)
		r.sb.WriteByte(')')
	case condIn:
		r.sb.WriteByte('(')
		r.sb.WriteString(c.col)
		r.sb.WriteByte(' ')
		r.sb.WriteString(c.op)
		if c.nph == 0 {
			r.sb.WriteString(" ())")
			return nil
		}
		r.sb.WriteString(" (")
		for i := 0; i < c.nph; i++ {
			if i > 0 {
				r.sb.WriteByte(',')
			}
			if i >= len(c.vals) {
				return errs.NewError("internal_error", "database: IN 条件参数数量不足")
			}
			r.sb.WriteString(r.bind(c.vals[i]))
		}
		r.sb.WriteString("))")
	case condLike:
		r.sb.WriteByte('(')
		r.sb.WriteString(c.col)
		r.sb.WriteString(" LIKE ")
		r.sb.WriteString(r.bind(c.val))
		r.sb.WriteByte(')')
	case condBetween:
		if len(c.vals) < 2 {
			return errs.NewError("internal_error", "database: BETWEEN 条件参数数量不足")
		}
		r.sb.WriteByte('(')
		r.sb.WriteString(c.col)
		r.sb.WriteString(" BETWEEN ")
		r.sb.WriteString(r.bind(c.vals[0]))
		r.sb.WriteString(" AND ")
		r.sb.WriteString(r.bind(c.vals[1]))
		r.sb.WriteByte(')')
	case condGroup:
		r.sb.WriteString("(")
		if err := b.renderConds(r, c.group); err != nil {
			return err
		}
		r.sb.WriteString(")")
	case condInSubquery:
		if c.sub == nil {
			return errs.NewError("internal_error", "database: IN 子查询条件缺少子查询")
		}
		r.sb.WriteByte('(')
		r.sb.WriteString(c.col)
		r.sb.WriteByte(' ')
		r.sb.WriteString(c.op)
		r.sb.WriteString(" (")
		if err := c.sub.renderSelect(r, true); err != nil {
			return err
		}
		r.sb.WriteString("))")
	case condExists:
		if c.sub == nil {
			return errs.NewError("internal_error", "database: EXISTS 条件缺少子查询")
		}
		r.sb.WriteByte('(')
		r.sb.WriteString(c.op)
		r.sb.WriteString(" (")
		if err := c.sub.renderSelect(r, true); err != nil {
			return err
		}
		r.sb.WriteString("))")
	case condCmpCol:
		r.sb.WriteByte('(')
		r.sb.WriteString(c.col)
		r.sb.WriteByte(' ')
		r.sb.WriteString(c.op)
		r.sb.WriteByte(' ')
		r.sb.WriteString(c.col2)
		r.sb.WriteByte(')')
	case condRaw:
		r.sb.WriteString("(")
		if err := renderRawPlaceholders(r, c.raw, c.vals); err != nil {
			return err
		}
		r.sb.WriteString(")")
	default:
		return errs.NewError("internal_error", "database: 未知条件类型")
	}
	return nil
}

// renderRawPlaceholders 将 raw 片段中的真实占位符按当前上下文渲染并绑定参数；
// 跳过单引号字符串、双引号/反引号标识符、-- 与 /* */ 注释、PG dollar-quoted 字符串，
// 因此字面量 '?' 不被误改写；真实占位符数量必须与绑定参数一致。
func renderRawPlaceholders(r *renderCtx, raw string, vals []any) error {
	count := 0
	i := 0
	n := len(raw)
	for i < n {
		ch := raw[i]
		switch {
		case ch == '\'' || ch == '"' || ch == '`':
			quoteCh := ch
			j := i + 1
			for j < n {
				if raw[j] == quoteCh {
					if j+1 < n && raw[j+1] == quoteCh {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			r.sb.WriteString(raw[i:j])
			i = j
		case ch == '-' && i+1 < n && raw[i+1] == '-':
			j := strings.IndexByte(raw[i:], '\n')
			if j < 0 {
				r.sb.WriteString(raw[i:])
				i = n
			} else {
				r.sb.WriteString(raw[i : i+j+1])
				i += j + 1
			}
		case ch == '/' && i+1 < n && raw[i+1] == '*':
			j := strings.Index(raw[i+2:], "*/")
			if j < 0 {
				r.sb.WriteString(raw[i:])
				i = n
			} else {
				end := i + 2 + j + 2
				r.sb.WriteString(raw[i:end])
				i = end
			}
		case ch == '$':
			// PG dollar-quoted 字符串（$tag$...$tag$ 或 $$...$$）
			j := i + 1
			for j < n && isDollarTagByte(raw[j]) {
				j++
			}
			if j < n && raw[j] == '$' {
				tag := raw[i : j+1]
				if k := strings.Index(raw[j+1:], tag); k >= 0 {
					end := j + 1 + k + len(tag)
					r.sb.WriteString(raw[i:end])
					i = end
					continue
				}
			}
			r.sb.WriteByte(ch)
			i++
		case ch == '?':
			var ph string
			if count < len(vals) {
				ph = r.bind(vals[count])
			} else {
				ph = r.ph.next()
			}
			count++
			r.sb.WriteString(ph)
			i++
		default:
			r.sb.WriteByte(ch)
			i++
		}
	}
	if count != len(vals) {
		return errs.NewError("invalid_argument",
			fmt.Sprintf("WhereRaw 占位符数量(%d)与绑定参数数量(%d)不一致（JSONB ? 运算符请改用 jsonb_exists(col, ?)）", count, len(vals)))
	}
	return nil
}

func isDollarTagByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// renderWhere 渲染 WHERE 条件主体：存在 ScopeWhere 时把用户条件整体加括号后
// 与作用域条件 AND，保证 OR 组合无法绕过作用域过滤（ADR-048）。
func (b *QueryBuilder) renderWhere(r *renderCtx) error {
	if len(b.scopes) == 0 {
		return b.renderConds(r, b.conds)
	}
	if len(b.conds) > 0 {
		if len(b.conds) > 1 {
			r.sb.WriteString("(")
		}
		if err := b.renderConds(r, b.conds); err != nil {
			return err
		}
		if len(b.conds) > 1 {
			r.sb.WriteString(")")
		}
		r.sb.WriteString(" AND ")
	}
	return b.renderConds(r, b.scopes)
}

// buildWherePh 以已有 ph 状态输出 WHERE 子句（供带前导占位符的写语句复用）。
func (b *QueryBuilder) buildWherePh(ph *phState) (string, []any, bool, error) {
	if len(b.conds) == 0 && len(b.scopes) == 0 {
		return "", nil, false, nil
	}
	r := &renderCtx{ph: ph}
	r.sb.Grow(128)
	r.sb.WriteString(" WHERE ")
	if err := b.renderWhere(r); err != nil {
		return "", nil, false, err
	}
	return r.sb.String(), r.args, true, nil
}
