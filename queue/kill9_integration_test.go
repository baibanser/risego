//go:build integration

// 真实进程级崩溃恢复测试（文档 05 §2 失败矩阵：queue 进程 kill -9 后任务重投）。
// 流程：dispatch 长任务 → 启动 killworker 子进程 → 确认任务 running →
// kill -9 模拟崩溃 → 租约到期 → 新 worker 重投并完成 → 标记恰 1 条。
package queue_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/queue"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"
)

var (
	k9Once sync.Once
	k9DB   *database.DB
	k9DSN  string
	k9Err  error
)

// k9TestDB 自包含 PG 环境助手（testcontainers / RISEGO_TEST_PG_DSN 双模式）。
func k9TestDB(t *testing.T) *database.DB {
	t.Helper()
	k9Once.Do(func() {
		ctx := context.Background()
		if dsn := os.Getenv("RISEGO_TEST_PG_DSN"); dsn != "" {
			pool, err := database.Open(ctx, database.Options{DSN: dsn})
			k9DB, k9DSN, k9Err = database.New(pool), dsn, err
			return
		}
		ctr, err := tcpg.Run(ctx, "postgres:16-alpine",
			tcpg.WithDatabase("risego"), tcpg.WithUsername("risego"), tcpg.WithPassword("risego"))
		if err != nil {
			k9Err = err
			return
		}
		t.Cleanup(func() { _ = ctr.Terminate(ctx) })
		dsn, _ := ctr.ConnectionString(ctx, "sslmode=disable")
		pool, err := database.Open(ctx, database.Options{DSN: dsn})
		k9DB, k9DSN, k9Err = database.New(pool), dsn, err
	})
	if k9Err != nil {
		t.Skipf("PG 集成环境不可用: %v", k9Err)
	}
	return k9DB
}

// kill9Job 任务体（子进程与本进程各自定义同构类型，payload JSON 兼容）。
type kill9Job struct {
	Sleep  time.Duration `json:"sleep"`
	Marker string        `json:"marker"`
}

func (j kill9Job) Name() string { return "kill9" }

func (j kill9Job) Handle(ctx context.Context) error { return nil }

func TestPGQueueKill9CrashRecovery(t *testing.T) {
	db := k9TestDB(t)
	ctx := context.Background()
	if err := queue.EnsureTables(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(ctx, `CREATE TABLE IF NOT EXISTS kill9_marker (
  id BIGSERIAL PRIMARY KEY, marker TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = db.Raw(cctx, `DROP TABLE IF EXISTS kill9_marker`)
		_, _ = db.Raw(cctx, `DELETE FROM "rise_jobs"`)
		_, _ = db.Raw(cctx, `DELETE FROM "rise_failed_jobs"`)
	})
	_, _ = db.Raw(ctx, `DELETE FROM kill9_marker WHERE marker = 'm1'`)
	_, _ = db.Raw(ctx, `DELETE FROM "rise_jobs" WHERE name = 'kill9'`)
	_, _ = db.Raw(ctx, `DELETE FROM "rise_failed_jobs" WHERE name = 'kill9'`)
	markerCount := func() int64 {
		n, _ := database.Sum[int64](context.Background(), db.Table("kill9_marker").Where("marker", "m1"), "id")
		return n
	}

	// 构建 killworker 子进程（显式路径构建 testdata 辅助程序）
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "killworker")
	build := exec.Command("go", "build", "-o", bin, "./testdata/killworker")
	build.Dir = repoRoot
	build.Env = append(os.Environ(), "RISEGO_TEST_PG_DSN="+k9DSN, "KILL9_LEASE=2s")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 killworker 失败: %v\n%s", err, out)
	}

	// 投递长任务（2s sleep > 观察窗口）
	if err := queue.DispatchDB(ctx, db, kill9Job{Sleep: 2 * time.Second, Marker: "m1"}); err != nil {
		t.Fatal(err)
	}

	// 启动 worker 子进程
	worker := exec.Command(bin, "queue:work")
	worker.Env = append(os.Environ(), "RISEGO_TEST_PG_DSN="+k9DSN, "KILL9_LEASE=2s")
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}

	waitFor := func(cond func() bool, timeout time.Duration, what string) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("超时：%s", what)
	}
	running := func() bool {
		n, _ := database.Sum[int64](ctx, db.Table("rise_jobs").Where("status", "running"), "id")
		return n > 0
	}
	waitFor(running, 10*time.Second, "任务应被认领为 running")

	// kill -9 模拟崩溃（任务未完成，标记 0 条）
	if err := worker.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = worker.Process.Wait()
	if n := markerCount(); n != 0 {
		t.Fatalf("崩溃前不应有标记: %d", n)
	}

	// 租约（2s）到期后，进程内新 worker 重投并完成（handler 直接写标记）
	time.Sleep(2200 * time.Millisecond)
	second := queue.NewWorker(
		queue.NewPostgresBackend(db),
		queue.HandlerRegistry{
			"kill9": func(payload []byte) (queue.Job, error) {
				return markerJob{db: db}, nil
			},
		},
		queue.WithPollInterval(100*time.Millisecond),
	)
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	_ = second.Run(runCtx)
	cancel()

	waitFor(func() bool { return markerCount() == 1 }, 5*time.Second, "标记应恰 1 条")
	n, _ := database.Sum[int64](ctx, db.Table("rise_jobs"), "id")
	if n != 0 {
		t.Fatalf("完成后任务行应删除: %d", n)
	}
}

// markerJob 第二 worker 的任务：直接写标记行（payload 的 marker 值沿用）。
type markerJob struct {
	db *database.DB
}

func (markerJob) Name() string { return "kill9" }

func (j markerJob) Handle(ctx context.Context) error {
	_, err := j.db.Raw(ctx, `INSERT INTO kill9_marker (marker) VALUES ($1)`, "m1")
	return err
}
