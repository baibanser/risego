package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadDotenvPrecedenceAndDisable：OS env 优先、.env 填充缺失项、可显式关闭、无文件合法。
func TestLoadDotenvPrecedenceAndDisable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	content := "\ufeff# comment\n" +
		"export RISEGO_TEST_A=from-dotenv\n" +
		"RISEGO_TEST_B=\"quoted value\"\n" +
		"RISEGO_TEST_C='single # keep'\n" +
		"RISEGO_TEST_D=postgres://u:p#w@localhost:5432/db?sslmode=disable # trailing\n" +
		"RISEGO_TEST_E=\"line1\\nline2\"\n" +
		"EMPTY=\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RISEGO_TEST_A", "from-os")
	t.Setenv("RISEGO_TEST_B", "")
	mustUnsetenv(t, "RISEGO_TEST_B")
	t.Setenv("RISEGO_TEST_C", "")
	mustUnsetenv(t, "RISEGO_TEST_C")
	t.Setenv("RISEGO_TEST_D", "")
	mustUnsetenv(t, "RISEGO_TEST_D")
	t.Setenv("RISEGO_TEST_E", "")
	mustUnsetenv(t, "RISEGO_TEST_E")
	t.Setenv("EMPTY", "")
	mustUnsetenv(t, "EMPTY")
	t.Setenv("RISEGO_NO_DOTENV", "")

	loaded, err := LoadDotenv(path)
	if err != nil || !loaded {
		t.Fatalf("LoadDotenv loaded=%v err=%v", loaded, err)
	}
	if got := os.Getenv("RISEGO_TEST_A"); got != "from-os" {
		t.Fatalf("OS 环境变量应优先，得到 %q", got)
	}
	if got := os.Getenv("RISEGO_TEST_B"); got != "quoted value" {
		t.Fatalf("双引号解析错误: %q", got)
	}
	if got := os.Getenv("RISEGO_TEST_C"); got != "single # keep" {
		t.Fatalf("单引号解析错误: %q", got)
	}
	if got := os.Getenv("RISEGO_TEST_D"); got != "postgres://u:p#w@localhost:5432/db?sslmode=disable" {
		t.Fatalf("未加引号值/行尾注释解析错误: %q", got)
	}
	if got := os.Getenv("RISEGO_TEST_E"); got != "line1\nline2" {
		t.Fatalf("转义解析错误: %q", got)
	}
	if _, ok := os.LookupEnv("EMPTY"); !ok || os.Getenv("EMPTY") != "" {
		t.Fatalf("空值应写入空串")
	}

	// RISEGO_NO_DOTENV 显式禁用。
	mustUnsetenv(t, "RISEGO_TEST_B")
	t.Setenv("RISEGO_NO_DOTENV", "1")
	loaded, err = LoadDotenv(path)
	if err != nil || loaded {
		t.Fatalf("RISEGO_NO_DOTENV 应跳过: loaded=%v err=%v", loaded, err)
	}
	if _, ok := os.LookupEnv("RISEGO_TEST_B"); ok {
		t.Fatal("禁用状态下不应写入环境变量")
	}

	// 不存在文件合法。
	t.Setenv("RISEGO_NO_DOTENV", "")
	if loaded, err := LoadDotenv(filepath.Join(dir, "missing.env")); err != nil || loaded {
		t.Fatalf("缺失 .env 应返回 (false,nil): loaded=%v err=%v", loaded, err)
	}
}

func TestLoadDotenvInvalidLineAndConfigIntegration(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.env")
	if err := os.WriteFile(bad, []byte("1BAD=value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDotenv(bad); err == nil {
		t.Fatal("非法键名应返回错误")
	}

	// 仅存在 .env（无 OS 环境变量）时，config.Load 应读到 DSN。
	cfgDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "database.yaml"), []byte("max_conns: 10\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("RISEGO_DATABASE_DSN=postgres://u:p@localhost:5432/app?sslmode=disable\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RISEGO_DATABASE_DSN", "")
	mustUnsetenv(t, "RISEGO_DATABASE_DSN")
	t.Setenv("RISEGO_NO_DOTENV", "")
	if _, err := LoadDotenv(envPath); err != nil {
		t.Fatal(err)
	}
	type dbCfg struct {
		DSN      string `yaml:"dsn"`
		MaxConns int    `yaml:"max_conns"`
	}
	got, err := Load[dbCfg]("database", WithDir(cfgDir))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.DSN != "postgres://u:p@localhost:5432/app?sslmode=disable" || got.MaxConns != 10 {
		t.Fatalf("仅 .env 来源的 DSN 应被 config.Load 读取: %+v", got)
	}
}

func mustUnsetenv(t *testing.T, key string) {
	t.Helper()
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
}
