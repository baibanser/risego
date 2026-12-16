// Package metrics 是可观测性指标（总纲 §11.2，命名冻结）：
// 指标名与标签在本包定义并有冻结测试；route 标签使用路由模板防高基数。
// 每个应用实例化一个 Metrics（经 App/middleware/database 选项接线），
// 不依赖包级全局单例（D03）。
package metrics

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// 冻结的指标名（总纲 §11.2；v1.4.0 E3 增补 queue_job_duration——规划文档
// §三.E「Worker 执行时间已有指标」此前与实际不符，本轮补齐）。
const (
	MetricHTTPRequests     = "risego_http_requests_total"
	MetricHTTPDuration     = "risego_http_request_duration_seconds"
	MetricHTTPInflight     = "risego_http_inflight_requests"
	MetricDBQueryDuration  = "risego_db_query_duration_seconds"
	MetricDBSlow           = "risego_db_slow_queries_total"
	MetricDBPoolConns      = "risego_db_pool_conns"
	MetricCacheOps         = "risego_cache_ops_total"
	MetricQueueJobs        = "risego_queue_jobs_total"
	MetricQueueLag         = "risego_queue_lag_seconds"
	MetricQueueJobDuration = "risego_queue_job_duration_seconds"
	MetricScheduleRuns     = "risego_schedule_runs_total"
)

// Metrics 指标集合（单实例一份）。
type Metrics struct {
	registry *prometheus.Registry

	httpRequests    *prometheus.CounterVec
	httpDuration    *prometheus.HistogramVec
	httpInflight    prometheus.Gauge
	dbQueryDuration *prometheus.HistogramVec
	dbSlow          *prometheus.CounterVec
	dbPoolConns     *prometheus.GaugeVec
	cacheOps        *prometheus.CounterVec
	queueJobs       *prometheus.CounterVec
	queueLag        *prometheus.GaugeVec
	queueJobDur     *prometheus.HistogramVec
	scheduleRuns    *prometheus.CounterVec
}

// New 构造指标集并注册到独立 registry。
func New() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{registry: reg}
	m.httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricHTTPRequests, Help: "HTTP 请求计数",
	}, []string{"method", "route", "status"})
	m.httpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: MetricHTTPDuration, Help: "HTTP 请求耗时",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5},
	}, []string{"method", "route"})
	m.httpInflight = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: MetricHTTPInflight, Help: "进行中的 HTTP 请求数",
	})
	m.dbQueryDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: MetricDBQueryDuration, Help: "数据库查询耗时",
		Buckets: []float64{.001, .005, .01, .05, .1, .2, .5, 1, 5},
	}, []string{"table", "op"})
	m.dbSlow = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricDBSlow, Help: "慢 SQL 计数（>200ms，总纲 §8.8）",
	}, []string{"table"})
	m.dbPoolConns = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: MetricDBPoolConns, Help: "连接池状态",
	}, []string{"state"})
	m.cacheOps = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricCacheOps, Help: "缓存操作计数",
	}, []string{"driver", "op", "result"})
	m.queueJobs = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricQueueJobs, Help: "队列任务计数",
	}, []string{"queue", "result"})
	m.queueLag = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: MetricQueueLag, Help: "队列积压秒数",
	}, []string{"queue"})
	m.queueJobDur = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: MetricQueueJobDuration, Help: "任务执行耗时（Handle 端到端）",
		Buckets: []float64{.01, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
	}, []string{"queue", "result"})
	m.scheduleRuns = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: MetricScheduleRuns, Help: "调度任务执行计数",
	}, []string{"task", "result"})
	reg.MustRegister(m.httpRequests, m.httpDuration, m.httpInflight,
		m.dbQueryDuration, m.dbSlow, m.dbPoolConns,
		m.cacheOps, m.queueJobs, m.queueLag, m.queueJobDur, m.scheduleRuns)
	return m
}

// Registry 返回指标注册表（挂 promhttp handler 用）。
func (m *Metrics) Registry() *prometheus.Registry { return m.registry }

// Handler /metrics 端点处理器。
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// ---- HTTP ----

// ObserveHTTP 记录一次请求；route MUST 为路由模板（如 /users/{id}），
// 未匹配路由固定 "unmatched" 防高基数（总纲 §11.2）。
func (m *Metrics) ObserveHTTP(method, route string, status int, d time.Duration) {
	if m == nil {
		return
	}
	method = normalizeHTTPMethod(method)
	if route == "" {
		route = "unmatched"
	}
	m.httpRequests.WithLabelValues(method, route, itoa(status)).Inc()
	m.httpDuration.WithLabelValues(method, route).Observe(d.Seconds())
}

// normalizeHTTPMethod 限制 method 标签基数：仅保留常见标准方法，其余归为 OTHER。
// net/http 可接受任意合法 token 作为请求方法，直接作为标签会造成高基数。
func normalizeHTTPMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

// IncInflight / DecInflight 进行中请求计数。
func (m *Metrics) IncInflight() {
	if m != nil {
		m.httpInflight.Inc()
	}
}

func (m *Metrics) DecInflight() {
	if m != nil {
		m.httpInflight.Dec()
	}
}

// ---- 数据库 ----

// SlowSQLThreshold 慢 SQL 阈值（总纲 §8.8）。
const SlowSQLThreshold = 200 * time.Millisecond

// ObserveDBQuery 记录查询耗时；超默认阈值（200ms）计入慢 SQL。
func (m *Metrics) ObserveDBQuery(table, op string, d time.Duration) {
	m.ObserveDBQueryWithSlowThreshold(table, op, d, SlowSQLThreshold)
}

// ObserveDBQueryWithSlowThreshold 按实际配置的慢 SQL 阈值记录耗时与慢查询计数
// （v1.7.7：与 database.WithSlowQueryThreshold / 慢日志阈值保持一致）。
func (m *Metrics) ObserveDBQueryWithSlowThreshold(table, op string, d, threshold time.Duration) {
	if m == nil {
		return
	}
	if threshold <= 0 {
		threshold = SlowSQLThreshold
	}
	m.dbQueryDuration.WithLabelValues(table, op).Observe(d.Seconds())
	if d > threshold {
		m.dbSlow.WithLabelValues(table).Inc()
	}
}

// SetDBPoolConns 连接池状态（state: idle/used/max）。
func (m *Metrics) SetDBPoolConns(idle, used, max uint32) {
	if m == nil {
		return
	}
	m.dbPoolConns.WithLabelValues("idle").Set(float64(idle))
	m.dbPoolConns.WithLabelValues("used").Set(float64(used))
	m.dbPoolConns.WithLabelValues("max").Set(float64(max))
}

// ---- 缓存 / 队列 / 调度 ----

// IncCacheOp 记录缓存操作（result: hit/miss/error）。
func (m *Metrics) IncCacheOp(driver, op, result string) {
	if m != nil {
		m.cacheOps.WithLabelValues(driver, op, result).Inc()
	}
}

// IncQueueJob 记录队列任务结果（result: done/retry/failed）。
func (m *Metrics) IncQueueJob(queueName, result string) {
	if m != nil {
		m.queueJobs.WithLabelValues(queueName, result).Inc()
	}
}

// ObserveQueueJobDuration 记录任务执行耗时（v1.4.0 E3；result:
// done/retry/failed——与 IncQueueJob 的 result 维度对齐）。
func (m *Metrics) ObserveQueueJobDuration(queueName, result string, d time.Duration) {
	if m != nil {
		m.queueJobDur.WithLabelValues(queueName, result).Observe(d.Seconds())
	}
}

// SetQueueLag 队列积压秒数。
func (m *Metrics) SetQueueLag(queueName string, secs float64) {
	if m != nil {
		m.queueLag.WithLabelValues(queueName).Set(secs)
	}
}

// IncScheduleRun 记录调度执行（result: ok/failed/skipped）。
func (m *Metrics) IncScheduleRun(task, result string) {
	if m != nil {
		m.scheduleRuns.WithLabelValues(task, result).Inc()
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
