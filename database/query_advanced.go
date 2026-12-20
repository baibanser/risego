package database

import (
	"github.com/baibanser/risego/v2/errs"
)

func (b *QueryBuilder) hasExplicitRange() bool {
	return b.page > 0 || (b.hasLimit && b.limit > 0) || b.noLimit
}

// validateEmbeddedQuery 校验将被冻结嵌入的子查询（子查询/CTE/关联条件）。
func validateEmbeddedQuery(kind string, sub *QueryBuilder) error {
	if sub == nil {
		return errs.NewError("invalid_argument", "database: "+kind+" 子查询不能为 nil")
	}
	if sub.err != nil {
		return sub.err
	}
	if !sub.hasExplicitRange() {
		return errs.NewError("invalid_argument",
			"database: "+kind+" 子查询必须显式声明 Limit/Page/NoLimit（避免默认 LIMIT 0 静默空集）")
	}
	if sub.lockClause != "" {
		return errs.NewError("invalid_argument", "database: "+kind+" 子查询不支持行锁")
	}
	return nil
}

func (b *QueryBuilder) WhereInSubquery(col string, sub *QueryBuilder) *QueryBuilder {
	return b.addSubqueryCond("IN", col, sub)
}

func (b *QueryBuilder) WhereNotInSubquery(col string, sub *QueryBuilder) *QueryBuilder {
	return b.addSubqueryCond("NOT IN", col, sub)
}

func (b *QueryBuilder) addSubqueryCond(op, col string, sub *QueryBuilder) *QueryBuilder {
	if b.err != nil {
		return b
	}
	c := b.checkIdent("列", col)
	if b.err != nil {
		return b
	}
	if sub == b {
		return b.fail(errs.NewError("invalid_argument", "database: 子查询不能引用自身"))
	}
	if err := validateEmbeddedQuery("WhereInSubquery", sub); err != nil {
		return b.fail(err)
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condInSubquery, col: c, op: op, sub: sub.clone()})
	return b
}

func (b *QueryBuilder) WhereExists(sub *QueryBuilder) *QueryBuilder {
	return b.addExistsCond("EXISTS", sub)
}

func (b *QueryBuilder) WhereNotExists(sub *QueryBuilder) *QueryBuilder {
	return b.addExistsCond("NOT EXISTS", sub)
}

func (b *QueryBuilder) addExistsCond(op string, sub *QueryBuilder) *QueryBuilder {
	if b.err != nil {
		return b
	}
	if sub == b {
		return b.fail(errs.NewError("invalid_argument", "database: 子查询不能引用自身"))
	}
	if err := validateEmbeddedQuery("WhereExists", sub); err != nil {
		return b.fail(err)
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condExists, op: op, sub: sub.clone()})
	return b
}

// WhereColumn 添加列与列比较条件（关联子查询常用；运算符复用 Join 白名单）。
func (b *QueryBuilder) WhereColumn(col, op, otherCol string) *QueryBuilder {
	if b.err != nil {
		return b
	}
	if !joinOps[op] {
		return b.fail(errs.NewError("invalid_argument", "WhereColumn 运算符不在白名单: "+op))
	}
	left := b.checkIdent("列", col)
	right := b.checkIdent("列", otherCol)
	if b.err != nil {
		return b
	}
	b.conds = append(b.conds, cond{conn: "AND", kind: condCmpCol, col: left, op: op, col2: right})
	return b
}

// With 添加非递归 CTE：WITH "name" AS (sub) ...；子查询须显式声明 Limit/Page/NoLimit。
func (b *QueryBuilder) With(name string, sub *QueryBuilder) *QueryBuilder {
	if b.err != nil {
		return b
	}
	qn, err := quote(name)
	if err != nil {
		return b.fail(err)
	}
	if sub == b {
		return b.fail(errs.NewError("invalid_argument", "database: With 子查询不能引用自身"))
	}
	if err := validateEmbeddedQuery("With", sub); err != nil {
		return b.fail(err)
	}
	for _, c := range b.ctes {
		if c.name == name {
			return b.fail(errs.NewError("invalid_argument", "database: With CTE 名称重复: "+name))
		}
	}
	b.ctes = append(b.ctes, cteDef{name: name, quoted: qn, query: sub.clone()})
	return b
}

func (b *QueryBuilder) rejectCTE(op string) error {
	if len(b.ctes) > 0 {
		return errs.NewError("invalid_argument", "database: "+op+" 暂不支持 WITH/CTE")
	}
	return nil
}

func (b *QueryBuilder) hasWindow() bool {
	for _, it := range b.selects {
		if it.window {
			return true
		}
	}
	return false
}

func (b *QueryBuilder) rejectAdvancedAggregate(op string) error {
	if len(b.ctes) > 0 {
		return errs.NewError("invalid_argument", "database: "+op+" 暂不支持 WITH/CTE")
	}
	if b.hasWindow() {
		return errs.NewError("invalid_argument", "database: "+op+" 暂不支持窗口表达式")
	}
	return nil
}
