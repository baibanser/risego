//go:build stress

package risego_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// TestStressHTTP 短程端到端压测/soak：统计 loopback 服务的 QPS / p50 / p95 / p99。
// 运行：go test -tags stress ./ -run TestStressHTTP -v -count=1
// 可用环境变量：STRESS_DURATION（默认 1s）、STRESS_CONCURRENCY（默认 8）、
// STRESS_MAX_P99_MS（默认 500ms）。
func TestStressHTTP(t *testing.T) {
	dur := time.Second
	if v := os.Getenv("STRESS_DURATION"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			dur = d
		}
	}
	conc := 8
	if v := os.Getenv("STRESS_CONCURRENCY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			conc = n
		}
	}
	maxP99 := 500 * time.Millisecond
	if v := os.Getenv("STRESS_MAX_P99_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxP99 = time.Duration(n) * time.Millisecond
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	app := risego.New(risego.WithListener(ln))
	app.Use(middleware.RequestID(), middleware.Recover())
	app.Routes(func(r *risego.Router) {
		r.Get("/ping", func(c *risego.Context) error { return c.Success("ok", map[string]any{"pong": true}) })
	})
	runCtx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- app.RunContext(runCtx) }()

	client := &http.Client{
		Transport: &http.Transport{MaxIdleConns: conc * 2, MaxIdleConnsPerHost: conc * 2},
		Timeout:   5 * time.Second,
	}
	url := "http://" + ln.Addr().String() + "/ping"
	// 预热连接
	for i := 0; i < conc; i++ {
		resp, err := client.Get(url)
		if err != nil {
			t.Fatalf("预热失败: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	var mu sync.Mutex
	lat := make([]time.Duration, 0, 4096)
	var errs atomic.Int64
	deadline := time.Now().Add(dur)
	var wg sync.WaitGroup
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				start := time.Now()
				resp, err := client.Get(url)
				elapsed := time.Since(start)
				if err != nil {
					errs.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					errs.Add(1)
				}
				mu.Lock()
				if len(lat) < 200000 {
					lat = append(lat, elapsed)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	client.CloseIdleConnections()
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunContext: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("服务未在期限内停机")
	}
	if errs.Load() > 0 {
		t.Fatalf("压测期间出现 %d 个错误", errs.Load())
	}
	if len(lat) == 0 {
		t.Fatal("未采集到请求时延")
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	pct := func(p float64) time.Duration {
		idx := int(float64(len(lat)-1) * p)
		return lat[idx]
	}
	qps := float64(len(lat)) / dur.Seconds()
	p99 := pct(0.99)
	t.Logf("stress: requests=%d qps=%.0f p50=%s p95=%s p99=%s concurrency=%d",
		len(lat), qps, pct(0.50), pct(0.95), p99, conc)
	if p99 > maxP99 {
		t.Fatalf("p99=%s 超过阈值 %s", p99, maxP99)
	}
}
