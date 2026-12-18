package orm

import (
	"context"
	"regexp"
	"strings"
	"sync"
)

const (
	defaultNPlusOneThreshold = 5
	defaultNPlusOneMaxArgs   = 2
	maxNPlusOneGroups        = 256
)

type nplusOneConfig struct {
	threshold int
	maxArgs   int
}

// NPlusOneOption 配置请求级 N+1 追踪器（ADR-046）。
type NPlusOneOption func(*nplusOneConfig)

// WithNPlusOneThreshold 设置同一 SQL 形态重复执行多少次后标记可疑（默认 5；n<=0 忽略）。
func WithNPlusOneThreshold(n int) NPlusOneOption {
	return func(c *nplusOneConfig) {
		if n > 0 {
			c.threshold = n
		}
	}
}

// WithNPlusOneMaxArgs 设置可疑查询允许的最大绑定参数数量（默认 2；n<=0 忽略）。
// 批量 IN 500 键查询参数多，不会因分块重复被误标；单键/少量参数循环查询会被发现。
func WithNPlusOneMaxArgs(n int) NPlusOneOption {
	return func(c *nplusOneConfig) {
		if n > 0 {
			c.maxArgs = n
		}
	}
}

type nplusOneContextKey struct{}

type nplusOneStat struct {
	table       string
	fingerprint string
	executions  int
	maxArgs     int
}

// NPlusOneTracker 请求/作用域级 ORM 读查询形态追踪器（只报告、不阻断、线程安全）。
type NPlusOneTracker struct {
	mu         sync.Mutex
	threshold  int
	maxArgs    int
	queryCount int
	groups     map[string]*nplusOneStat
	order      []string
}

// NPlusOneReport 追踪快照；不包含任何绑定参数值。
type NPlusOneReport struct {
	QueryCount int
	Groups     []NPlusOneGroup
}

// NPlusOneGroup 按表与归一化 SQL 形态聚合的读查询统计。
type NPlusOneGroup struct {
	Table       string
	Fingerprint string // 归一化 SQL 形态（$n 替换为 ?、折叠多值 IN、无参数值）
	Executions  int
	MaxArgs     int
	Suspicious  bool // 重复次数 >= 阈值且最大参数数 <= 阈值
}

// TrackNPlusOne 在当前请求/调用链 context 上创建 N+1 追踪器（ADR-046）。
// 不加 tracker 时 ORM 读路径零额外统计；只采集 Repository.queryRows（Get/First/
// Paginate/Cursor/Find/Load*/关系加载），不采集写操作、Count 与原生 DB.Query/Raw。
func TrackNPlusOne(ctx context.Context, opts ...NPlusOneOption) (context.Context, *NPlusOneTracker) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := nplusOneConfig{threshold: defaultNPlusOneThreshold, maxArgs: defaultNPlusOneMaxArgs}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	t := &NPlusOneTracker{
		threshold: cfg.threshold,
		maxArgs:   cfg.maxArgs,
		groups:    make(map[string]*nplusOneStat),
	}
	return context.WithValue(ctx, nplusOneContextKey{}, t), t
}

func nplusOneFromContext(ctx context.Context) *NPlusOneTracker {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(nplusOneContextKey{}).(*NPlusOneTracker)
	return t
}

func (t *NPlusOneTracker) recordQuery(table, sqlStr string, argCount int) {
	if t == nil {
		return
	}
	fp := normalizeNPlusOneSQL(sqlStr)
	key := table + "\x00" + fp
	t.mu.Lock()
	defer t.mu.Unlock()
	t.queryCount++
	g := t.groups[key]
	if g == nil {
		if len(t.groups) >= maxNPlusOneGroups {
			return // 指纹条数上限：忽略新指纹，保持内存有界
		}
		g = &nplusOneStat{table: table, fingerprint: fp}
		t.groups[key] = g
		t.order = append(t.order, key)
	}
	g.executions++
	if argCount > g.maxArgs {
		g.maxArgs = argCount
	}
}

// Report 返回线程安全快照；按首次出现顺序列出聚合组。
func (t *NPlusOneTracker) Report() NPlusOneReport {
	if t == nil {
		return NPlusOneReport{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := NPlusOneReport{
		QueryCount: t.queryCount,
		Groups:     make([]NPlusOneGroup, 0, len(t.order)),
	}
	for _, key := range t.order {
		g := t.groups[key]
		if g == nil {
			continue
		}
		out.Groups = append(out.Groups, NPlusOneGroup{
			Table:       g.table,
			Fingerprint: g.fingerprint,
			Executions:  g.executions,
			MaxArgs:     g.maxArgs,
			Suspicious:  g.executions >= t.threshold && g.maxArgs <= t.maxArgs,
		})
	}
	return out
}

var nPlusOneInPattern = regexp.MustCompile(`(?i)\bIN\s*\(\s*\?(?:\s*,\s*\?)+\s*\)`)

// normalizeNPlusOneSQL 把 SQL 归一化为无参数值的稳定形态：
// $n → ?、压缩空白、折叠多值 IN (?, ?, ...) 为 IN (?)。
func normalizeNPlusOneSQL(sqlStr string) string {
	var sb strings.Builder
	sb.Grow(len(sqlStr))
	for i := 0; i < len(sqlStr); i++ {
		ch := sqlStr[i]
		if ch == '$' && i+1 < len(sqlStr) && sqlStr[i+1] >= '0' && sqlStr[i+1] <= '9' {
			sb.WriteByte('?')
			i++
			for i+1 < len(sqlStr) && sqlStr[i+1] >= '0' && sqlStr[i+1] <= '9' {
				i++
			}
			continue
		}
		sb.WriteByte(ch)
	}
	shape := strings.Join(strings.Fields(sb.String()), " ")
	return nPlusOneInPattern.ReplaceAllString(shape, "IN (?)")
}
