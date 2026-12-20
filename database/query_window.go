package database

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// WindowFunc 支持的窗口函数白名单（R-13/ADR-045：不接受任意函数名字符串）。
type WindowFunc int

const (
	WindowRowNumber WindowFunc = iota // ROW_NUMBER()
	WindowRank                        // RANK()
	WindowDenseRank                   // DENSE_RANK()
	WindowSum                         // SUM(col)
	WindowAvg                         // AVG(col)
	WindowCount                       // COUNT(col) / COUNT(*)
	WindowMin                         // MIN(col)
	WindowMax                         // MAX(col)
	WindowLag                         // LAG(col, offset)
	WindowLead                        // LEAD(col, offset)
)

func windowFuncName(fn WindowFunc) (string, bool) {
	switch fn {
	case WindowRowNumber:
		return "ROW_NUMBER", true
	case WindowRank:
		return "RANK", true
	case WindowDenseRank:
		return "DENSE_RANK", true
	case WindowSum:
		return "SUM", true
	case WindowAvg:
		return "AVG", true
	case WindowCount:
		return "COUNT", true
	case WindowMin:
		return "MIN", true
	case WindowMax:
		return "MAX", true
	case WindowLag:
		return "LAG", true
	case WindowLead:
		return "LEAD", true
	}
	return "", false
}

// WindowFrameMode 窗口 frame 模式（ROWS / RANGE）。
type WindowFrameMode int

const (
	WindowFrameRows WindowFrameMode = iota
	WindowFrameRange
)

type windowBoundKind int

const (
	windowBoundInvalid windowBoundKind = iota
	windowBoundUnboundedPreceding
	windowBoundPreceding
	windowBoundCurrentRow
	windowBoundFollowing
	windowBoundUnboundedFollowing
)

// WindowFrameBound 窗口 frame 边界（由 WindowUnboundedPreceding 等构造器创建）。
type WindowFrameBound struct {
	kind   windowBoundKind
	offset int
}

// WindowUnboundedPreceding 构造 UNBOUNDED PRECEDING 边界。
func WindowUnboundedPreceding() WindowFrameBound {
	return WindowFrameBound{kind: windowBoundUnboundedPreceding}
}

// WindowCurrentRow 构造 CURRENT ROW 边界。
func WindowCurrentRow() WindowFrameBound {
	return WindowFrameBound{kind: windowBoundCurrentRow}
}

// WindowPreceding 构造 n PRECEDING 边界（n 必须 >= 0，否则 frame 构建报错）。
func WindowPreceding(n int) WindowFrameBound {
	return WindowFrameBound{kind: windowBoundPreceding, offset: n}
}

// WindowFollowing 构造 n FOLLOWING 边界（n 必须 >= 0，否则 frame 构建报错）。
func WindowFollowing(n int) WindowFrameBound {
	return WindowFrameBound{kind: windowBoundFollowing, offset: n}
}

// WindowUnboundedFollowing 构造 UNBOUNDED FOLLOWING 边界。
func WindowUnboundedFollowing() WindowFrameBound {
	return WindowFrameBound{kind: windowBoundUnboundedFollowing}
}

// WindowExpr 受控窗口表达式构建器：由 NewWindow 创建，使用
// PartitionBy/OrderBy/Offset/As 以及 RowsBetween/RangeBetween 配置后经
// QueryBuilder.SelectWindow 加入 SELECT 列表。
type WindowExpr struct {
	fn         WindowFunc
	col        string
	colSet     bool
	offset     int
	partition  []string
	orders     []string
	alias      string
	frameMode  WindowFrameMode
	frameStart WindowFrameBound
	frameEnd   WindowFrameBound
	hasFrame   bool
	err        error
}

// NewWindow 创建窗口表达式；排名函数不接受 col，SUM/AVG/MIN/MAX/LAG/LEAD 需要列名，
// COUNT 空列表示 COUNT(*)；LAG/LEAD 默认 offset=1。
func NewWindow(fn WindowFunc, col string) *WindowExpr {
	w := &WindowExpr{fn: fn, offset: 1}
	name, ok := windowFuncName(fn)
	if !ok {
		w.err = errs.NewError("invalid_argument", fmt.Sprintf("database: 不支持的窗口函数: %d", int(fn)))
		return w
	}
	switch fn {
	case WindowRowNumber, WindowRank, WindowDenseRank:
		if strings.TrimSpace(col) != "" {
			w.err = errs.NewError("invalid_argument", "database: "+name+" 不接受列参数")
		}
	case WindowCount:
		if col != "" {
			q, err := quoteQualified(col)
			if err != nil {
				w.err = err
				return w
			}
			w.col, w.colSet = q, true
		}
	default:
		if strings.TrimSpace(col) == "" {
			w.err = errs.NewError("invalid_argument", "database: "+name+" 需要列名")
			return w
		}
		q, err := quoteQualified(col)
		if err != nil {
			w.err = err
			return w
		}
		w.col, w.colSet = q, true
	}
	return w
}

// Offset 设置 LAG/LEAD 的偏移量（仅这两个函数支持；n 必须 >= 0）。
func (w *WindowExpr) Offset(n int) *WindowExpr {
	if w == nil {
		return &WindowExpr{err: errs.NewError("invalid_argument", "database: WindowExpr 不能为 nil")}
	}
	if w.err != nil {
		return w
	}
	if w.fn != WindowLag && w.fn != WindowLead {
		w.err = errs.NewError("invalid_argument", "database: Offset 仅支持 LAG/LEAD")
		return w
	}
	if n < 0 {
		w.err = errs.NewError("invalid_argument", "database: 窗口偏移量不能为负数")
		return w
	}
	w.offset = n
	return w
}

// PartitionBy 追加 PARTITION BY 列（标识符白名单校验；可多次调用累积）。
func (w *WindowExpr) PartitionBy(cols ...string) *WindowExpr {
	if w == nil {
		return &WindowExpr{err: errs.NewError("invalid_argument", "database: WindowExpr 不能为 nil")}
	}
	if w.err != nil {
		return w
	}
	for _, c := range cols {
		q, err := quoteQualified(c)
		if err != nil {
			w.err = err
			return w
		}
		w.partition = append(w.partition, q)
	}
	return w
}

// OrderBy 追加窗口内排序（方向仅允许 Asc/Desc）。
func (w *WindowExpr) OrderBy(col string, dir Direction) *WindowExpr {
	if w == nil {
		return &WindowExpr{err: errs.NewError("invalid_argument", "database: WindowExpr 不能为 nil")}
	}
	if w.err != nil {
		return w
	}
	if dir != Asc && dir != Desc {
		w.err = errs.NewError("invalid_argument", "database: 窗口 OrderBy 方向仅允许 Asc/Desc")
		return w
	}
	q, err := quoteQualified(col)
	if err != nil {
		w.err = err
		return w
	}
	w.orders = append(w.orders, q+" "+string(dir))
	return w
}

// As 设置窗口表达式输出别名（必填，标识符白名单校验）。
func (w *WindowExpr) As(alias string) *WindowExpr {
	if w == nil {
		return &WindowExpr{err: errs.NewError("invalid_argument", "database: WindowExpr 不能为 nil")}
	}
	if w.err != nil {
		return w
	}
	q, err := quote(alias)
	if err != nil {
		w.err = err
		return w
	}
	w.alias = q
	return w
}

// RowsBetween 设置 ROWS BETWEEN start AND end frame（再次调用覆盖前值）。
func (w *WindowExpr) RowsBetween(start, end WindowFrameBound) *WindowExpr {
	return w.setFrame(WindowFrameRows, start, end)
}

// RangeBetween 设置 RANGE BETWEEN start AND end frame（再次调用覆盖前值）。
// RANGE 带 PRECEDING/FOLLOWING 偏移时要求恰有一个 ORDER BY 列（PostgreSQL 规则）。
func (w *WindowExpr) RangeBetween(start, end WindowFrameBound) *WindowExpr {
	return w.setFrame(WindowFrameRange, start, end)
}

func (w *WindowExpr) setFrame(mode WindowFrameMode, start, end WindowFrameBound) *WindowExpr {
	if w == nil {
		return &WindowExpr{err: errs.NewError("invalid_argument", "database: WindowExpr 不能为 nil")}
	}
	if w.err != nil {
		return w
	}
	if err := validateWindowFrame(mode, start, end, len(w.orders)); err != nil {
		w.err = err
		return w
	}
	w.frameMode, w.frameStart, w.frameEnd, w.hasFrame = mode, start, end, true
	return w
}

func validateWindowFrame(mode WindowFrameMode, start, end WindowFrameBound, orderCount int) error {
	if mode != WindowFrameRows && mode != WindowFrameRange {
		return errs.NewError("invalid_argument", "database: 不支持的窗口 frame 模式")
	}
	if start.kind == windowBoundInvalid || end.kind == windowBoundInvalid {
		return errs.NewError("invalid_argument", "database: 窗口 frame 边界无效")
	}
	if start.kind == windowBoundUnboundedFollowing {
		return errs.NewError("invalid_argument", "database: frame 起点不能是 UNBOUNDED FOLLOWING")
	}
	if end.kind == windowBoundUnboundedPreceding {
		return errs.NewError("invalid_argument", "database: frame 终点不能是 UNBOUNDED PRECEDING")
	}
	if start.offset < 0 || end.offset < 0 {
		return errs.NewError("invalid_argument", "database: 窗口 frame 偏移量不能为负数")
	}
	if compareWindowBounds(start, end) > 0 {
		return errs.NewError("invalid_argument", "database: 窗口 frame 起点不能晚于终点")
	}
	if mode == WindowFrameRange && (hasFrameOffset(start) || hasFrameOffset(end)) && orderCount != 1 {
		return errs.NewError("invalid_argument", "database: RANGE 带偏移的窗口 frame 需要恰好一个 ORDER BY 列")
	}
	return nil
}

func hasFrameOffset(b WindowFrameBound) bool {
	return b.kind == windowBoundPreceding || b.kind == windowBoundFollowing
}

func windowBoundRank(kind windowBoundKind) int {
	switch kind {
	case windowBoundUnboundedPreceding:
		return 0
	case windowBoundPreceding:
		return 1
	case windowBoundCurrentRow:
		return 2
	case windowBoundFollowing:
		return 3
	case windowBoundUnboundedFollowing:
		return 4
	}
	return -1
}

// compareWindowBounds 返回 a 相对 b 的前后关系（-1 a 在前，1 a 在后，0 相等）。
func compareWindowBounds(a, b WindowFrameBound) int {
	ra, rb := windowBoundRank(a.kind), windowBoundRank(b.kind)
	if ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	if a.kind == windowBoundPreceding {
		if a.offset > b.offset { // 更早
			return -1
		}
		if a.offset < b.offset {
			return 1
		}
		return 0
	}
	if a.kind == windowBoundFollowing {
		if a.offset > b.offset { // 更晚
			return 1
		}
		if a.offset < b.offset {
			return -1
		}
		return 0
	}
	return 0
}

func windowBoundSQL(b WindowFrameBound) (string, error) {
	switch b.kind {
	case windowBoundUnboundedPreceding:
		return "UNBOUNDED PRECEDING", nil
	case windowBoundPreceding:
		if b.offset < 0 {
			return "", errs.NewError("invalid_argument", "database: 窗口 frame 偏移量不能为负数")
		}
		return strconv.Itoa(b.offset) + " PRECEDING", nil
	case windowBoundCurrentRow:
		return "CURRENT ROW", nil
	case windowBoundFollowing:
		if b.offset < 0 {
			return "", errs.NewError("invalid_argument", "database: 窗口 frame 偏移量不能为负数")
		}
		return strconv.Itoa(b.offset) + " FOLLOWING", nil
	case windowBoundUnboundedFollowing:
		return "UNBOUNDED FOLLOWING", nil
	default:
		return "", errs.NewError("invalid_argument", "database: 窗口 frame 边界无效")
	}
}

func (w *WindowExpr) build() (string, error) {
	if w == nil {
		return "", errs.NewError("invalid_argument", "database: SelectWindow 需要非 nil 窗口表达式")
	}
	if w.err != nil {
		return "", w.err
	}
	name, ok := windowFuncName(w.fn)
	if !ok {
		return "", errs.NewError("invalid_argument", fmt.Sprintf("database: 不支持的窗口函数: %d", int(w.fn)))
	}
	if w.alias == "" {
		return "", errs.NewError("invalid_argument", "database: 窗口表达式必须显式调用 As(alias)")
	}
	var sb strings.Builder
	switch w.fn {
	case WindowRowNumber, WindowRank, WindowDenseRank:
		sb.WriteString(name + "()")
	case WindowCount:
		if w.colSet {
			sb.WriteString("COUNT(" + w.col + ")")
		} else {
			sb.WriteString("COUNT(*)")
		}
	case WindowLag, WindowLead:
		sb.WriteString(name + "(" + w.col + ", " + strconv.Itoa(w.offset) + ")")
	default:
		sb.WriteString(name + "(" + w.col + ")")
	}
	sb.WriteString(" OVER (")
	wrote := false
	if len(w.partition) > 0 {
		sb.WriteString("PARTITION BY " + strings.Join(w.partition, ", "))
		wrote = true
	}
	if len(w.orders) > 0 {
		if wrote {
			sb.WriteString(" ")
		}
		sb.WriteString("ORDER BY " + strings.Join(w.orders, ", "))
		wrote = true
	}
	if w.hasFrame {
		if err := validateWindowFrame(w.frameMode, w.frameStart, w.frameEnd, len(w.orders)); err != nil {
			return "", err
		}
		startSQL, err := windowBoundSQL(w.frameStart)
		if err != nil {
			return "", err
		}
		endSQL, err := windowBoundSQL(w.frameEnd)
		if err != nil {
			return "", err
		}
		if wrote {
			sb.WriteString(" ")
		}
		modeSQL := "ROWS"
		if w.frameMode == WindowFrameRange {
			modeSQL = "RANGE"
		}
		sb.WriteString(modeSQL + " BETWEEN " + startSQL + " AND " + endSQL)
	}
	sb.WriteString(") AS " + w.alias)
	return sb.String(), nil
}

// SelectWindow 将窗口表达式快照加入 SELECT 列表（与 Field 混用时保持声明顺序）；
// 后续修改原 WindowExpr 不影响已加入查询。
func (b *QueryBuilder) SelectWindow(w *WindowExpr) *QueryBuilder {
	if b.err != nil {
		return b
	}
	sql, err := w.build()
	if err != nil {
		return b.fail(err)
	}
	b.selects = append(b.selects, selectItem{text: sql, window: true})
	return b
}
