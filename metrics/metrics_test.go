package metrics_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// 指标命名冻结（总纲 §11.2）——改名即破坏采集方，必须显式改本测试与文档。
func TestMetricNamesFrozen(t *testing.T) {
	if metrics.MetricHTTPRequests != "risego_http_requests_total" ||
		metrics.MetricHTTPDuration != "risego_http_request_duration_seconds" ||
		metrics.MetricHTTPInflight != "risego_http_inflight_requests" ||
		metrics.MetricDBQueryDuration != "risego_db_query_duration_seconds" ||
		metrics.MetricDBSlow != "risego_db_slow_queries_total" ||
		metrics.MetricDBPoolConns != "risego_db_pool_conns" ||
		metrics.MetricCacheOps != "risego_cache_ops_total" ||
		metrics.MetricQueueJobs != "risego_queue_jobs_total" ||
		metrics.MetricQueueLag != "risego_queue_lag_seconds" ||
		metrics.MetricQueueJobDuration != "risego_queue_job_duration_seconds" ||
		metrics.MetricScheduleRuns != "risego_schedule_runs_total" {
		t.Fatal("§11.2 指标名被修改：需同步文档与采集配置并评审")
	}
}

func TestHTTPMetrics(t *testing.T) {
	m := metrics.New()
	app := risego.New()
	app.Use(middleware.Metrics(m), middleware.Recover())
	app.Routes(func(r *risego.Router) {
		r.Get("/users/{id}", func(c *risego.Context) error { return c.Success("ok", nil) })
		r.Get("/boom", func(c *risego.Context) error { panic("x") })
	})
	// 正常请求：route 标签为模板
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/users/123", nil))
	if got := testutil.CollectAndCount(m.Registry(), metrics.MetricHTTPRequests); got != 1 {
		t.Fatalf("计数器应有一条序列: %d", got)
	}
	// 标签值为路由模板而非实际路径（防高基数，总纲 §11.2）
	metric, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, mf := range metric {
		if mf.GetName() == metrics.MetricHTTPRequests {
			for _, lbl := range mf.Metric[0].Label {
				if *lbl.Name == "route" && *lbl.Value != "/users/{id}" {
					t.Fatalf("route 标签应为模板: %s", *lbl.Value)
				}
				if *lbl.Name == "route" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("缺少 route 标签")
	}
	// 未匹配路由 → unmatched
	rec2 := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec2, httptest.NewRequest("GET", "/nope", nil))
	metric2, _ := m.Registry().Gather()
	for _, mf := range metric2 {
		if mf.GetName() == metrics.MetricHTTPRequests {
			for _, mm := range mf.Metric {
				for _, lbl := range mm.Label {
					if *lbl.Name == "route" && *lbl.Value == "/nope" {
						t.Fatal("未匹配路由不得用真实路径做标签（防高基数）")
					}
				}
			}
		}
	}
}

// /metrics 端点暴露（Handler 由 bootstrap 挂接）。
func TestMetricsHandler(t *testing.T) {
	m := metrics.New()
	m.ObserveDBQuery("user", "select", 10_000_000) // 10ms
	m.IncCacheOp("memory", "get", "hit")
	handler := m.Handler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics 端点应 200: %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		metrics.MetricDBQueryDuration,
		metrics.MetricCacheOps,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("指标输出缺少 %q", want)
		}
	}
}

// v1.7.7 P2-12：慢 SQL 指标按实际阈值统计（旧 ObserveDBQuery 保持默认 200ms 兼容）。
func TestObserveDBQueryWithSlowThreshold(t *testing.T) {
	m := metrics.New()
	m.ObserveDBQuery("user", "select", 10*time.Millisecond) // 默认阈值 200ms → 不计慢
	m.ObserveDBQueryWithSlowThreshold("user", "select", 2*time.Millisecond, time.Millisecond)
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	var slow float64
	for _, mf := range mfs {
		if mf.GetName() == metrics.MetricDBSlow {
			for _, met := range mf.GetMetric() {
				slow += met.GetCounter().GetValue()
			}
		}
	}
	if slow != 1 {
		t.Fatalf("仅自定义阈值下的 1 次查询应计入慢 SQL，实际 %v", slow)
	}
}

// v1.7.11 P2-01：任意自定义 HTTP 方法不得成为 Prometheus 标签，统一归一为 OTHER。
func TestHTTPMetricsMethodCardinality(t *testing.T) {
	m := metrics.New()
	app := risego.New()
	app.Use(middleware.Metrics(m))
	app.Routes(func(r *risego.Router) {
		r.Get("/x", func(c *risego.Context) error { return c.NoContent() })
	})
	for _, method := range []string{"EVIL1", "EVIL2", "BREW"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/x", nil)
		app.Handler().ServeHTTP(rec, req)
		_ = rec
	}
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	foundOther := false
	for _, mf := range mfs {
		if mf.GetName() != metrics.MetricHTTPRequests {
			continue
		}
		for _, met := range mf.GetMetric() {
			for _, lbl := range met.GetLabel() {
				if lbl.GetName() != "method" {
					continue
				}
				switch lbl.GetValue() {
				case "EVIL1", "EVIL2", "BREW":
					t.Fatalf("自定义方法不应作为标签: %q", lbl.GetValue())
				case "OTHER":
					foundOther = true
				}
			}
		}
	}
	if !foundOther {
		t.Fatal("自定义方法应归一化为 OTHER")
	}
}
