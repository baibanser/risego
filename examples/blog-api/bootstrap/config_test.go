package bootstrap

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/config"
)

// 示例配置文件的全部字段应可被 bootstrap 的 Config 结构严格加载并保持预期默认/示例值。
func TestBlogConfigFilesCompleteAndLoadable(t *testing.T) {
	dir := filepath.Join("..", "config")
	dbCfg, err := config.Load[DatabaseConfig]("database", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载 database.yaml: %v", err)
	}
	if dbCfg.DSN == "" || dbCfg.MaxConns != 20 || dbCfg.MinConns != 2 ||
		dbCfg.ConnMaxLifetime != 30*time.Minute || dbCfg.ConnectRetries != 0 ||
		dbCfg.ConnectRetryBackoff != 100*time.Millisecond {
		t.Fatalf("database.yaml 配置不完整/默认值漂移: %+v", dbCfg)
	}

	authCfg, err := config.Load[AuthConfig]("auth", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载 auth.yaml: %v", err)
	}
	if len(authCfg.Secret) < 32 || authCfg.Audience != "blog-api" {
		t.Fatalf("auth.yaml 配置不完整: secret_len=%d audience=%q", len(authCfg.Secret), authCfg.Audience)
	}

	appCfg, err := config.Load[AppConfig]("app", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载 app.yaml: %v", err)
	}
	if appCfg.Addr != ":8080" {
		t.Fatalf("app.yaml addr=%q，期望 :8080", appCfg.Addr)
	}

	viewCfg, err := config.Load[ViewConfig]("view", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载 view.yaml: %v", err)
	}
	if viewCfg.Directory != "view" {
		t.Fatalf("view.yaml directory=%q，期望 view", viewCfg.Directory)
	}

	cacheCfg, err := config.Load[CacheConfig]("cache", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载 cache.yaml: %v", err)
	}
	if cacheCfg.Driver != "memory" {
		t.Fatalf("cache.yaml driver=%q，期望 memory", cacheCfg.Driver)
	}
	store, closeFn, err := newCacheStore(cacheCfg)
	if err != nil || store == nil || closeFn != nil {
		t.Fatalf("memory 缓存构造失败: store=%v closeFnSet=%v err=%v", store, closeFn != nil, err)
	}

	queueCfg, err := config.Load[QueueConfig]("queue", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载 queue.yaml: %v", err)
	}
	if queueCfg.Concurrency != 4 || queueCfg.PollInterval != 500*time.Millisecond ||
		queueCfg.Lease != 5*time.Minute || queueCfg.ShutdownTimeout != 30*time.Second {
		t.Fatalf("queue.yaml 配置不符: %+v", queueCfg)
	}
	if _, err := workerOptions(queueCfg); err != nil {
		t.Fatalf("queue 配置应可转为 Worker Option: %v", err)
	}
	if _, _, err := newCacheStore(CacheConfig{Driver: "invalid"}); err == nil {
		t.Fatal("非法 cache.driver 应被拒绝")
	}
	if _, err := workerOptions(QueueConfig{}); err == nil {
		t.Fatal("零值 queue 配置应被拒绝")
	}
}
