// Package orm 是 RiseGo 泛型 ORM（D05，基于 pgx）：
// 反射仅用于结构体 → 列映射且首次解析后缓存（D06）；Find 未命中返回
// errs.ErrNotFound（ADR-001）；软删除/时间戳/列名遵循文档 04 §2 与 ADR-004。
//
// 分层：只依赖 database 与 errs，MUST NOT 依赖根包 risego（文档 02 §2.2）。
package orm

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// identRe 合法标识符（表名/列名）段规则——与 database.identRe 同一白名单
// 思路（CORE-007）：字母/下划线开头，仅字母数字下划线；schema 限定的
// a.b 形式按段校验。
var identRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// validTableIdent 校验表名：单段标识符或 schema.table（最多两段）。
func validTableIdent(name string) bool {
	if name == "" {
		return false
	}
	segs := strings.Split(name, ".")
	if len(segs) > 2 {
		return false
	}
	for _, seg := range segs {
		if !identRe.MatchString(seg) {
			return false
		}
	}
	return true
}

// validColumnIdent 校验列名：必须是单段标识符，不允许 schema 限定形式。
func validColumnIdent(name string) bool {
	return name != "" && !strings.Contains(name, ".") && identRe.MatchString(name)
}

// Model 推荐嵌入的基础结构（文档 04 §2）：
// ID 自增主键 + ADR-004 默认列名（可经 Repository 选项覆盖）。
type Model struct {
	ID        int64      `db:"id"`
	CreatedAt time.Time  `db:"created_at"`
	UpdatedAt time.Time  `db:"updated_at"`
	DeletedAt *time.Time `db:"deleted_at"`
}

// UUIDModel UUID 主键模型推荐嵌入结构（ADR-011，v1.1.2）：
// ID 为 UUID 字符串（DB 端 gen_random_uuid() 生成；Create 回填）。
// 配合 orm.WithUUIDPK[T]() 使用；CursorPaginate 与关联加载已支持 UUID 主键（见 ADR-011 与相关测试）。
type UUIDModel struct {
	ID        string     `db:"id"`
	CreatedAt time.Time  `db:"created_at"`
	UpdatedAt time.Time  `db:"updated_at"`
	DeletedAt *time.Time `db:"deleted_at"`
}

var metaCache sync.Map // reflect.Type → *metaData

type metaData struct {
	typ      reflect.Type
	table    string
	pkCol    string
	pkIndex  []int
	uuidPK   bool             // ADR-011：UUID 字符串主键
	cols     []string         // 插入/全量更新列（按声明序；不含 pk 与软删除列）
	colIndex map[string][]int // 列名 → 字段索引路径（映射用）
	defaults map[string]bool  // 带 default 标签的列（Create 插入零值时省略并由 DB DEFAULT 生效）
	created  string           // created_at 列名（"" = 无时间戳）
	createdI []int
	updated  string
	updatedI []int
	deleted  string // 软删除列名（"" = 无软删除）
	deletedI []int
	plans    planCache // 列集合 → []colPlan 有界映射计划缓存（P-03：哈希键零分配、容量上限防无界）
}

// colPlan 列索引 → 结构体字段索引路径的映射计划。
type colPlan struct {
	col int
	idx []int
}

const maxPlanCacheEntries = 128

type planCacheEntry struct {
	hash uint64
	cols []string
	plan []colPlan
}

// planCache 每 metaData 独立的有界 FIFO 计划缓存（列集合通常固定，哈希命中逐列比较防碰撞）。
type planCache struct {
	mu      sync.RWMutex
	entries []planCacheEntry
}

func hashPlanCols(cols []string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	for _, c := range cols {
		for i := 0; i < len(c); i++ {
			h ^= uint64(c[i])
			h *= prime64
		}
		h ^= 0 // 分隔符，仅改善分布；命中由逐列比较保证正确
		h *= prime64
	}
	return h
}

func equalPlanCols(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// planFor 按列名列表返回缓存的映射计划：哈希键零分配、逐列比较防碰撞，
// 缓存容量上限 128，超限淘汰最旧项；返回的 plan 为只读共享切片。
func (m *metaData) planFor(cols []string) []colPlan {
	h := hashPlanCols(cols)
	m.plans.mu.RLock()
	for i := range m.plans.entries {
		e := &m.plans.entries[i]
		if e.hash == h && equalPlanCols(e.cols, cols) {
			plan := e.plan
			m.plans.mu.RUnlock()
			return plan
		}
	}
	m.plans.mu.RUnlock()

	plan := make([]colPlan, 0, len(cols))
	for i, name := range cols {
		if idx, ok := m.colIndex[name]; ok {
			plan = append(plan, colPlan{col: i, idx: idx})
		}
	}
	m.plans.mu.Lock()
	for i := range m.plans.entries {
		e := &m.plans.entries[i]
		if e.hash == h && equalPlanCols(e.cols, cols) {
			existing := e.plan
			m.plans.mu.Unlock()
			return existing
		}
	}
	if len(m.plans.entries) >= maxPlanCacheEntries {
		copy(m.plans.entries, m.plans.entries[1:])
		m.plans.entries = m.plans.entries[:len(m.plans.entries)-1]
	}
	m.plans.entries = append(m.plans.entries, planCacheEntry{
		hash: h,
		cols: append([]string(nil), cols...),
		plan: plan,
	})
	m.plans.mu.Unlock()
	return plan
}

// parseName TP 心智的表名推导（D20）：snake_case 单数，源码已核实
// TP5.1 Loader::parseName 不做复数化（User → user，UserGroup → user_group）。
func parseName(name string) string {
	var sb strings.Builder
	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				sb.WriteByte('_')
			}
			sb.WriteRune(r + ('a' - 'A'))
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

type metaOptions struct {
	createdCol string // 覆盖 created_at（ADR-004）
	updatedCol string
	deletedCol string
	uuidPK     bool // ADR-011：主键为 UUID 字符串
}

func parseMeta[T any](o metaOptions) (*metaData, error) {
	typ := reflect.TypeOf(*new(T))
	if typ.Kind() != reflect.Struct {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 必须为结构体值类型（请使用 orm.New[T] 而非指针模型类型）", typ))
	}
	if v, ok := metaCache.Load(cacheKey(typ, o)); ok {
		return v.(*metaData), nil
	}
	m := &metaData{typ: typ, colIndex: map[string][]int{}, defaults: map[string]bool{}, uuidPK: o.uuidPK}
	if tn, ok := any(new(T)).(interface{ TableName() string }); ok {
		m.table = tn.TableName()
	} else {
		m.table = parseName(typ.Name())
	}
	// CORE-007：表名合法性在初始化阶段校验，禁止静默生成非法 SQL 标识符
	if !validTableIdent(m.table) {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 表名 %q 非法（须为字母/下划线开头，仅字母数字下划线，schema 限定用 a.b）", typ, m.table))
	}
	// ADR-004：列名覆盖——模型字段名不变，默认列名改写。
	// Q5：覆盖参数也须为合法标识符（构造期报错，CORE-007 同款）。
	if o.createdCol != "" {
		if !validColumnIdent(o.createdCol) {
			return nil, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: created 列覆盖参数 %q 非法（须为字母/下划线开头，仅字母数字下划线）", o.createdCol))
		}
		m.created = o.createdCol
	} else {
		m.created = "created_at"
	}
	if o.updatedCol != "" {
		if !validColumnIdent(o.updatedCol) {
			return nil, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: updated 列覆盖参数 %q 非法（须为字母/下划线开头，仅字母数字下划线）", o.updatedCol))
		}
		m.updated = o.updatedCol
	} else {
		m.updated = "updated_at"
	}
	if o.deletedCol != "" {
		if !validColumnIdent(o.deletedCol) {
			return nil, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: deleted 列覆盖参数 %q 非法（须为字母/下划线开头，仅字母数字下划线）", o.deletedCol))
		}
		m.deleted = o.deletedCol
	} else {
		m.deleted = "deleted_at"
	}
	if err := m.walk(typ, nil, 0); err != nil {
		return nil, err
	}
	// P2-02：显式覆盖的列必须有对应字段；默认时间戳/软删除列缺失时关闭对应能力，
	// 避免生成指向不存在列的 SQL 条件。
	if o.createdCol != "" && m.createdI == nil {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 定义 created 列覆盖 %q 但模型无对应 time.Time 字段", typ, o.createdCol))
	}
	if o.updatedCol != "" && m.updatedI == nil {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 定义 updated 列覆盖 %q 但模型无对应 time.Time 字段", typ, o.updatedCol))
	}
	if o.deletedCol != "" && m.deletedI == nil {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 定义 deleted 列覆盖 %q 但模型无对应 *time.Time 字段", typ, o.deletedCol))
	}
	if m.createdI == nil {
		m.created = ""
	}
	if m.updatedI == nil {
		m.updated = ""
	}
	if m.deletedI == nil {
		m.deleted = ""
	}
	if m.pkCol == "" {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 缺少主键列（默认字段 ID → id）", typ))
	}
	metaCache.Store(cacheKey(typ, o), m)
	return m, nil
}

func cacheKey(t reflect.Type, o metaOptions) cacheKeyStruct {
	return cacheKeyStruct{t: t, c: o.createdCol, u: o.updatedCol, d: o.deletedCol, up: o.uuidPK}
}

type cacheKeyStruct struct {
	t       reflect.Type
	c, u, d string
	up      bool
}

// walk 递归展平字段（嵌入深度 ≤2），收集列映射与特殊列。
func (m *metaData) walk(t reflect.Type, prefix []int, depth int) error {
	if depth > 2 {
		return errs.NewError("invalid_argument", fmt.Sprintf("orm: %s 嵌入结构体层级过深", m.typ))
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		idx := append(append([]int(nil), prefix...), i)
		// 嵌入结构体展平（orm.Model）
		if f.Anonymous && f.Type.Kind() == reflect.Struct && f.Tag.Get("db") == "" {
			if err := m.walk(f.Type, idx, depth+1); err != nil {
				return err
			}
			continue
		}
		// D18：float 一律拒绝（含 *float32/*float64 指针字段；金额必须 decimal/pgtype.Numeric）
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		switch ft.Kind() {
		case reflect.Float32, reflect.Float64:
			return errs.NewError("invalid_argument",
				fmt.Sprintf("orm: %s.%s 为 %s——D18 禁止 float（含指针；金额用 decimal/pgtype.Numeric）",
					m.typ, f.Name, f.Type))
		}
		col := f.Tag.Get("db")
		if col == "" {
			col = parseName(f.Name)
		}
		if col == "-" {
			continue
		}
		// ADR-004 覆盖：默认列名改写（模型字段名不变）。
		// Q5：先映射后校验——重复检查发生在最终列名上，杜绝
		// 「普通字段先声明、时间戳列替换后静默覆盖」与 cols 重复列
		// （v1.3.3 CORE-007 的残留缺口：查重在替换之前、替换后二次写入）。
		if col == "created_at" && m.created != "created_at" {
			col = m.created
		}
		if col == "updated_at" && m.updated != "updated_at" {
			col = m.updated
		}
		if col == "deleted_at" && m.deleted != "deleted_at" {
			col = m.deleted
		}
		// CORE-007：列名合法性校验（db 标签或字段名推导均适用）
		if !validColumnIdent(col) {
			return errs.NewError("invalid_argument",
				fmt.Sprintf("orm: %s.%s 列名 %q 非法（须为字母/下划线开头，仅字母数字下划线）",
					m.typ, f.Name, col))
		}
		// CORE-007/Q5：最终列名重复检查 + 单次写入
		if _, dup := m.colIndex[col]; dup {
			return errs.NewError("invalid_argument",
				fmt.Sprintf("orm: %s 列名 %q 重复定义（db 标签或嵌入结构体字段冲突）", m.typ, col))
		}
		m.colIndex[col] = idx
		if f.Tag.Get("default") != "" {
			m.defaults[col] = true
		}
		// Q5：时间戳/软删除列类型守卫——非时间字段占据这些列会静默丢失
		// 时间戳写入（createdI/updatedI 错指或缺失），构造期直接报错。
		createdT := reflect.TypeOf(time.Time{})
		deletedT := reflect.TypeOf((*time.Time)(nil))
		switch col {
		case m.deleted:
			if f.Type != deletedT {
				return errs.NewError("invalid_argument",
					fmt.Sprintf("orm: %s.%s 列 %q 为软删除列，字段必须为 *time.Time（实际 %s）", m.typ, f.Name, col, f.Type))
			}
			m.deletedI = idx
		case m.created:
			if f.Type != createdT {
				return errs.NewError("invalid_argument",
					fmt.Sprintf("orm: %s.%s 列 %q 为创建时间列，字段必须为 time.Time（实际 %s）", m.typ, f.Name, col, f.Type))
			}
			m.createdI = idx
		case m.updated:
			if f.Type != createdT {
				return errs.NewError("invalid_argument",
					fmt.Sprintf("orm: %s.%s 列 %q 为更新时间列，字段必须为 time.Time（实际 %s）", m.typ, f.Name, col, f.Type))
			}
			m.updatedI = idx
		}
		// 主键：列 id 且整型；uuidPK 选项放行 String Kind（ADR-011）
		if col == "id" && m.pkCol == "" {
			if isIntKind(f.Type.Kind()) || (m.uuidPK && f.Type.Kind() == reflect.String) {
				m.pkCol = col
				m.pkIndex = idx
			}
		}
		// 插入/全量更新列：排除 pk 与软删除列
		if col != m.pkCol && col != m.deleted {
			m.cols = append(m.cols, col)
		}
	}
	return nil
}

func isIntKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

// insertValues 从模型取插入列的值（不含 pk/软删除；时间戳由调用方先行写入模型）。
func (m *metaData) insertValues(v reflect.Value) ([]string, []any) {
	cols := make([]string, 0, len(m.cols))
	args := make([]any, 0, len(m.cols))
	for _, col := range m.cols {
		idx, ok := m.colIndex[col]
		if !ok {
			continue
		}
		cols = append(cols, col)
		args = append(args, fieldByIndex(v, idx).Interface())
	}
	return cols, args
}

// insertValuesForCreateAll 批量插入的固定列集：仅当 default 列在所有行均为零值时省略
// （混合零/非零行时保留该列以保持 InsertAll 行键一致；零值行按显式 0 写入）。
func (m *metaData) insertValuesForCreateAll(v reflect.Value, omit map[string]bool) ([]string, []any) {
	cols := make([]string, 0, len(m.cols))
	args := make([]any, 0, len(m.cols))
	for _, col := range m.cols {
		idx, ok := m.colIndex[col]
		if !ok || omit[col] {
			continue
		}
		cols = append(cols, col)
		args = append(args, fieldByIndex(v, idx).Interface())
	}
	return cols, args
}

// insertValuesForInsert 用于 Create（及 Save 主键零值走 Create）的插入取值：
// 带 default 标签且当前为零值的列不写入，由数据库 DEFAULT 生效；返回被省略的
// 默认列名单，供 INSERT ... RETURNING 回填模型字段。Save 更新路径仍用 insertValues 写全列。
func (m *metaData) insertValuesForInsert(v reflect.Value) (cols []string, args []any, omittedDefaults []string) {
	cols = make([]string, 0, len(m.cols))
	args = make([]any, 0, len(m.cols))
	for _, col := range m.cols {
		idx, ok := m.colIndex[col]
		if !ok {
			continue
		}
		fv := fieldByIndex(v, idx)
		if m.defaults[col] && fv.IsZero() {
			omittedDefaults = append(omittedDefaults, col)
			continue
		}
		cols = append(cols, col)
		args = append(args, fv.Interface())
	}
	return cols, args, omittedDefaults
}

func fieldByIndex(v reflect.Value, idx []int) reflect.Value {
	for _, i := range idx {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}
			}
			v = v.Elem()
		}
		v = v.Field(i)
	}
	return v
}
