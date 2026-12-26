package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/errs"
)

type databaseCfg struct {
	DSN      string `config:"required"`
	MaxConns int    `yaml:"max_conns"`
	Workers  int    // 无 yaml 标签 → 字段名小写 "workers"
	Debug    bool
}

func setupDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, k := range []string{"RISEGO_DATABASE_DSN", "RISEGO_DATABASE_MAXCONNS", "RISEGO_DATABASE_DEBUG"} {
			_ = os.Unsetenv(k)
		}
	})
	return dir
}

func TestLoadFromYAML(t *testing.T) {
	dir := setupDir(t, map[string]string{
		"database.yaml": "dsn: postgres://yaml@x/db\nmax_conns: 20\nworkers: 3\ndebug: true\n",
	})
	cfg, err := config.Load[databaseCfg]("database", config.WithDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DSN != "postgres://yaml@x/db" || cfg.MaxConns != 20 || cfg.Workers != 3 || !cfg.Debug {
		t.Fatalf("加载不符: %+v", cfg)
	}
}

func TestEnvOverridesYAML(t *testing.T) {
	dir := setupDir(t, map[string]string{
		"database.yaml": "dsn: postgres://yaml@x/db\nworkers: 1\n",
	})
	t.Setenv("RISEGO_DATABASE_DSN", "postgres://env@x/db")
	t.Setenv("RISEGO_DATABASE_MAXCONNS", "50")
	cfg, err := config.Load[databaseCfg]("database", config.WithDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DSN != "postgres://env@x/db" {
		t.Fatalf("env 应覆盖 yaml: %q", cfg.DSN)
	}
	if cfg.MaxConns != 50 {
		t.Fatalf("env MaxConns 应生效: %d", cfg.MaxConns)
	}
	if cfg.Workers != 1 {
		t.Fatalf("无 env 覆盖的字段应保留 yaml 值: %d", cfg.Workers)
	}
}

func TestRequiredValidation(t *testing.T) {
	dir := setupDir(t, map[string]string{"database.yaml": "workers: 1\n"})
	_, err := config.Load[databaseCfg]("database", config.WithDir(dir))
	if err == nil || !strings.Contains(err.Error(), "缺少必填配置") || !strings.Contains(err.Error(), "DSN") {
		t.Fatalf("required 缺失应报错并带配置键: %v", err)
	}
	// env 提供 required → 通过
	t.Setenv("RISEGO_DATABASE_DSN", "postgres://env@x/db")
	if _, err := config.Load[databaseCfg]("database", config.WithDir(dir)); err != nil {
		t.Fatalf("env 提供 required 后应通过: %v", err)
	}
}

func TestBadYAML(t *testing.T) {
	dir := setupDir(t, map[string]string{"database.yaml": "dsn: [unclosed\n"})
	_, err := config.Load[databaseCfg]("database", config.WithDir(dir))
	if err == nil || !strings.Contains(err.Error(), "解析失败") {
		t.Fatalf("坏 yaml 应报解析错误: %v", err)
	}
}

func TestEnvInvalidValue(t *testing.T) {
	dir := setupDir(t, map[string]string{"database.yaml": "dsn: x\n"})
	t.Setenv("RISEGO_DATABASE_MAXCONNS", "not-a-number")
	_, err := config.Load[databaseCfg]("database", config.WithDir(dir))
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("env 非法值应报 invalid_argument: %v", err)
	}
}

func TestCheck(t *testing.T) {
	dir := setupDir(t, map[string]string{
		"app.yaml": "name: myapp\n",
		"bad.yaml": "a: [unclosed\n",
	})
	problems := config.Check(dir, "app", "bad", "missing")
	if len(problems) != 2 {
		t.Fatalf("应报 2 个问题（bad 解析失败 + missing 不存在）: %v", problems)
	}
	if !strings.Contains(problems[0], "bad.yaml") {
		t.Fatalf("问题应含文件名: %v", problems)
	}
}

func TestCheckRejectsInvalidConfigName(t *testing.T) {
	dir := t.TempDir()
	problems := config.Check(dir, "", "../escape", `sub\name`, "missing")
	if len(problems) != 4 {
		t.Fatalf("应报 4 个问题（3 个非法名 + 1 个不存在）: %v", problems)
	}
	for i := 0; i < 3; i++ {
		if !strings.Contains(problems[i], "非法配置名") {
			t.Fatalf("第 %d 个问题应为非法配置名: %v", i, problems)
		}
	}
}

// v1.6.1（ADR-024）：Load 指针泛型必须返回明确错误而不是反射 panic。
func TestLoadPointerTypeRejected(t *testing.T) {
	dir := setupDir(t, map[string]string{"database.yaml": "dsn: x\n"})
	_, err := config.Load[*databaseCfg]("database", config.WithDir(dir))
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("指针泛型应返回 invalid_argument: %v", err)
	}
}

// v1.7.0（ADR-025）：CheckWithSchemas 追加应用类型化校验。
func TestCheckWithSchemas(t *testing.T) {
	dir := setupDir(t, map[string]string{"app.yaml": "name: ok\n"})
	fail := config.Schema{Name: "app", Validate: func(dir string) []string { return []string{"缺少 DSN"} }}
	problems := config.CheckWithSchemas(dir, []string{"app"}, fail)
	if len(problems) != 1 || !strings.Contains(problems[0], "app: 缺少 DSN") {
		t.Fatalf("类型化校验问题未追加: %v", problems)
	}
	pass := config.Schema{Name: "app", Validate: func(dir string) []string { return nil }}
	if p := config.CheckWithSchemas(dir, []string{"app"}, pass); len(p) != 0 {
		t.Fatalf("通过 schema 不应报错: %v", p)
	}
	// nil Validate 与空问题被忽略
	if p := config.CheckWithSchemas(dir, []string{"app"}, config.Schema{Name: "empty"}); len(p) != 0 {
		t.Fatalf("nil schema 应跳过: %v", p)
	}
}

// v1.7.5：严格 YAML 拒绝未知字段；嵌套 env 覆盖与 time.Duration 支持；整数拒绝尾随垃圾。
func TestStrictYAMLAndNestedDurationEnv(t *testing.T) {
	dir := setupDir(t, map[string]string{
		"database.yaml": "dsn: x\nunknown_field: 1\n",
	})
	if _, err := config.Load[databaseCfg]("database", config.WithDir(dir)); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未知 YAML 字段应报 invalid_argument: %v", err)
	}

	type nestedCfg struct {
		Name string
		DB   struct {
			Timeout time.Duration
			Retries int
		} `yaml:"db"`
	}
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "app.yaml"), []byte("name: demo\ndb:\n  timeout: 5s\n  retries: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load[nestedCfg]("app", config.WithDir(dir2))
	if err != nil {
		t.Fatalf("嵌套配置加载失败: %v", err)
	}
	// 未匹配 env 名时保留 yaml 值
	if cfg.DB.Timeout != 5*time.Second || cfg.DB.Retries != 2 {
		t.Fatalf("未匹配 env 应保留 yaml 值: %+v", cfg.DB)
	}
	dir3 := t.TempDir()
	t.Setenv("RISEGO_APP_DB_TIMEOUT", "250ms")
	t.Setenv("RISEGO_APP_DB_RETRIES", "7")
	cfg2, err := config.Load[nestedCfg]("app", config.WithDir(dir3))
	if err != nil {
		t.Fatalf("嵌套 env 覆盖失败: %v", err)
	}
	if cfg2.DB.Timeout != 250*time.Millisecond || cfg2.DB.Retries != 7 {
		t.Fatalf("嵌套 env 覆盖不符: timeout=%v retries=%d", cfg2.DB.Timeout, cfg2.DB.Retries)
	}
	// 整数尾随垃圾应拒绝
	t.Setenv("RISEGO_DATABASE_MAXCONNS", "12abc")
	dir4 := setupDir(t, map[string]string{"database.yaml": "dsn: x\n"})
	if _, err := config.Load[databaseCfg]("database", config.WithDir(dir4)); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("整数尾随垃圾应报错: %v", err)
	}
}

// v1.7.7：覆盖 WithEnvPrefix、MustLoad 与严格环境变量解析失败分支。
func TestConfigOptionsAndStrictEnvErrors(t *testing.T) {
	type cfg struct {
		N int `config:"required"`
		B bool
		S string
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.yaml"), []byte("n: 1\nb: true\ns: ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg1, err := config.Load[cfg]("x", config.WithDir(dir), config.WithEnvPrefix("CUSTOM"))
	if err != nil || cfg1.N != 1 || !cfg1.B {
		t.Fatalf("WithEnvPrefix/Load: %+v %v", cfg1, err)
	}
	t.Setenv("CUSTOM_X_N", "12")
	cfg2, err := config.Load[cfg]("x", config.WithDir(dir), config.WithEnvPrefix("CUSTOM"))
	if err != nil || cfg2.N != 12 {
		t.Fatalf("自定义前缀 env 未生效: %+v %v", cfg2, err)
	}
	if got := config.MustLoad[cfg]("x", config.WithDir(dir)); got.N != 1 {
		t.Fatalf("MustLoad: %+v", got)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("MustLoad 缺失必填应 panic")
			}
		}()
		_ = config.MustLoad[cfg]("missing_required", config.WithDir(dir))
	}()
	for _, tc := range []struct{ k, v string }{
		{"CUSTOM_X_N", "12abc"},
		{"CUSTOM_X_B", "notbool"},
	} {
		t.Setenv(tc.k, tc.v)
		if _, err := config.Load[cfg]("x", config.WithDir(dir), config.WithEnvPrefix("CUSTOM")); err == nil {
			t.Fatalf("非法环境变量 %s=%q 应报错", tc.k, tc.v)
		}
		_ = os.Unsetenv(tc.k)
	}
}

type moduleBillingCfg struct {
	Prefix string `yaml:"prefix" config:"required"`
	Limit  int    `yaml:"limit"`
	Alt    struct {
		Retries int `yaml:"retries"`
	} `yaml:"alt"`
	Timeout time.Duration `yaml:"timeout"`
}

// v1.8.0 模块配置约定（ADR-068）：config/<module>.yaml + RISEGO_<MODULE>_<Go字段名> 覆盖；
// 与全局配置隔离；未知 YAML 字段/缺失 required 报错。
func TestModuleNamespaceConfigConvention(t *testing.T) {
	dir := setupDir(t, map[string]string{
		"billing.yaml": "prefix: billing\nlimit: 5\nalt:\n  retries: 2\ntimeout: 2s\n",
		"app.yaml":     "name: demo\n",
	})
	t.Setenv("RISEGO_BILLING_LIMIT", "9")
	t.Setenv("RISEGO_BILLING_ALT_RETRIES", "4")
	cfg, err := config.Load[moduleBillingCfg]("billing", config.WithDir(dir))
	if err != nil {
		t.Fatalf("加载模块配置失败: %v", err)
	}
	if cfg.Prefix != "billing" || cfg.Limit != 9 || cfg.Alt.Retries != 4 || cfg.Timeout != 2*time.Second {
		t.Fatalf("模块配置/嵌套 env/时长不符: %+v", cfg)
	}

	type appCfg struct {
		Name string `yaml:"name"`
	}
	app, err := config.Load[appCfg]("app", config.WithDir(dir))
	if err != nil || app.Name != "demo" {
		t.Fatalf("全局配置不应被模块配置影响: %+v %v", app, err)
	}

	badDir := setupDir(t, map[string]string{"billing.yaml": "prefix: x\nunknown_key: 1\n"})
	if _, err := config.Load[moduleBillingCfg]("billing", config.WithDir(badDir)); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("模块配置未知 YAML 字段应报 invalid_argument: %v", err)
	}

	missingDir := t.TempDir()
	if _, err := config.Load[moduleBillingCfg]("billing", config.WithDir(missingDir)); err == nil || !strings.Contains(err.Error(), "缺少必填配置") {
		t.Fatalf("模块配置缺少 required 字段应报错: %v", err)
	}
}
