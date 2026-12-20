package bootstrap

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/config"
)

type catalogConfig struct {
	Currency     string        `yaml:"currency"`
	RefreshAfter time.Duration `yaml:"refresh_after"`
}

type databaseConfig struct {
	DSN      string `yaml:"dsn"`
	MaxConns int    `yaml:"max_conns"`
	MinConns int    `yaml:"min_conns"`
}

type ordersConfig struct {
	DefaultQuantity int  `yaml:"default_quantity"`
	AllowBackorder  bool `yaml:"allow_backorder"`
}

// 模块配置约定（ADR-068）：config/<module>.yaml + RISEGO_<MODULE>_<Go字段名大写> 覆盖。
func TestModuleCatalogConfigConvention(t *testing.T) {
	dir := filepath.Join("..", "config")
	t.Setenv("RISEGO_CATALOG_CURRENCY", "USD")
	cfg, err := config.Load[catalogConfig]("catalog", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载模块配置失败: %v", err)
	}
	if cfg.Currency != "USD" || cfg.RefreshAfter != 5*time.Minute {
		t.Fatalf("模块配置 env 覆盖/时长不符: %+v", cfg)
	}
	dbCfg, err := config.Load[databaseConfig]("database", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载可选 database 配置失败: %v", err)
	}
	if dbCfg.DSN != "" {
		t.Fatalf("示例 database.yaml 默认应为空 DSN: %+v", dbCfg)
	}
}

// RG20-021：两个模块配置互相独立（config/<module>.yaml + 各自 env 前缀，不隐式合并）。
func TestModuleOrdersConfigIndependent(t *testing.T) {
	dir := filepath.Join("..", "config")
	t.Setenv("RISEGO_CATALOG_CURRENCY", "USD")
	t.Setenv("RISEGO_ORDERS_DEFAULTQUANTITY", "3")
	cat, err := config.Load[catalogConfig]("catalog", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载 catalog 配置失败: %v", err)
	}
	ord, err := config.Load[ordersConfig]("orders", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载 orders 配置失败: %v", err)
	}
	if cat.Currency != "USD" || cat.RefreshAfter != 5*time.Minute {
		t.Fatalf("catalog 配置不符: %+v", cat)
	}
	if ord.DefaultQuantity != 3 || ord.AllowBackorder {
		t.Fatalf("orders 配置不符: %+v", ord)
	}
	// 模块配置不互相串扰：未设置 catalog env 时回落到本模块 YAML。
	if err := os.Unsetenv("RISEGO_CATALOG_CURRENCY"); err != nil {
		t.Fatal(err)
	}
	cat2, err := config.Load[catalogConfig]("catalog", config.WithDir(dir))
	if err != nil || cat2.Currency != "CNY" {
		t.Fatalf("catalog 配置应回落本模块 YAML: %+v err=%v", cat2, err)
	}
	// 未知字段严格拒绝（config.KnownFields）。
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "orders.yaml"), []byte("unknown_field: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load[ordersConfig]("orders", config.WithDir(badDir)); err == nil {
		t.Fatal("模块配置未知字段应被 config.Load 拒绝")
	}
}
