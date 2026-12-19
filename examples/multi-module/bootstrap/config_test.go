package bootstrap

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/baibanser/risego/config"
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
