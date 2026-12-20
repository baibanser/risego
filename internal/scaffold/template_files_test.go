package scaffold

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/errs"
)

// RG20-010/011：Starter 模板文件集、默认配置与依赖/初始化边界的内存级测试
// （不写 .env.example，避免依赖磁盘生成；NewProject 落盘由既有 scaffold/e2e 覆盖）。
func renderedFiles(t *testing.T, tpl string) map[string]string {
	t.Helper()
	files, err := renderProjectFiles("example.com/app", "v2.0.0-alpha.1", tpl)
	if err != nil {
		t.Fatalf("renderProjectFiles(%q): %v", tpl, err)
	}
	out := make(map[string]string, len(files))
	for _, f := range files {
		out[f.rel] = string(f.out)
	}
	return out
}

func TestMinimalTemplateConfigSubsetAndBoundaries(t *testing.T) {
	files := renderedFiles(t, TemplateMinimal)

	if _, ok := files["config/database.yaml"]; !ok {
		t.Fatal("minimal 应生成 config/database.yaml")
	}
	for _, rel := range []string{
		"config/app.yaml", "config/auth.yaml", "config/cache.yaml",
		"config/log.yaml", "config/queue.yaml", "config/session.yaml",
	} {
		if _, ok := files[rel]; ok {
			t.Fatalf("minimal 不应生成未读取的配置 %s", rel)
		}
	}
	configFiles := 0
	for rel := range files {
		if strings.HasPrefix(rel, "config/") && strings.HasSuffix(rel, ".yaml") {
			configFiles++
		}
	}
	if configFiles != 1 {
		t.Fatalf("minimal 只应生成 1 个配置文件，实际 %d", configFiles)
	}

	env := files[".env.example"]
	for _, want := range []string{
		"RISEGO_APP_ADDR=:8080", "RISEGO_DATABASE_DSN", "RISEGO_DATABASE_MAXCONNS", "RISEGO_DATABASE_MINCONNS",
	} {
		if !strings.Contains(env, want) {
			t.Fatalf("minimal .env.example 缺少 %q:\n%s", want, env)
		}
	}
	for _, notWant := range []string{
		"METRICS_TOKEN", "RISEGO_AUTH_SECRET", "REDIS_ADDR", "OTEL_EXPORTER_OTLP_ENDPOINT", "RISEGO_LOG_FORMAT",
	} {
		if strings.Contains(env, notWant) {
			t.Fatalf("minimal .env.example 不应出现生产设施变量 %q:\n%s", notWant, env)
		}
	}

	boot := files["bootstrap/app.go"]
	if got := configLoads(boot); len(got) != 1 || got[0] != "database" {
		t.Fatalf("minimal bootstrap 只应加载 database 配置，实际 %v", got)
	}
	for _, notWant := range []string{
		`"github.com/baibanser/risego/v2/tenant"`, "WithTenant", "TenantFromClaim", "RequireTenant",
		"sessionredis", "middleware.TokenAuth", "middleware.CSRF", "middleware.RateLimit",
		"OTEL_EXPORTER_OTLP_ENDPOINT", "REDIS_ADDR", "METRICS_TOKEN",
	} {
		if strings.Contains(boot, notWant) {
			t.Fatalf("minimal bootstrap 不应初始化专业/生产能力 %q", notWant)
		}
	}

	readme := files["README.md"]
	for _, want := range []string{"config/database.yaml", "RISEGO_DATABASE_DSN", "--template api"} {
		if !strings.Contains(readme, want) {
			t.Fatalf("minimal README 缺少 %q", want)
		}
	}
}

func TestStarterTemplatesConfigFilesMatchBootstrapAndYAML(t *testing.T) {
	allConfigs := []string{"app", "auth", "cache", "database", "log", "queue", "session"}
	for _, tpl := range []string{TemplateMinimal, TemplateAPI, TemplateWeb, TemplateAdmin} {
		t.Run(tpl, func(t *testing.T) {
			files := renderedFiles(t, tpl)

			// 写出的 YAML 必须可被 config.Check 解析（注释占位等价空配置）。
			dir := filepath.Join(t.TempDir(), "config")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			var names []string
			for rel, content := range files {
				if strings.HasPrefix(rel, "config/") && strings.HasSuffix(rel, ".yaml") {
					name := strings.TrimSuffix(strings.TrimPrefix(rel, "config/"), ".yaml")
					names = append(names, name)
					if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(content), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if problems := config.Check(dir, names...); len(problems) != 0 {
				t.Fatalf("%s 生成的配置 YAML 解析失败: %v", tpl, problems)
			}

			// bootstrap 中 config.Load 的名称必须都有对应生成文件；禁止隐式读取不存在的配置。
			boot := files["bootstrap/app.go"]
			loaded := configLoads(boot)
			if len(loaded) == 0 {
				t.Fatalf("%s bootstrap 未发现 config.Load", tpl)
			}
			for _, name := range loaded {
				if _, ok := files["config/"+name+".yaml"]; !ok {
					t.Fatalf("%s bootstrap 加载了未生成的配置 %q（已生成配置: %v）", tpl, name, names)
				}
			}

			hasConfig := map[string]bool{}
			for _, n := range names {
				hasConfig[n] = true
			}
			if tpl == TemplateMinimal {
				if hasConfig["auth"] || hasConfig["cache"] || hasConfig["log"] || hasConfig["queue"] || hasConfig["session"] || hasConfig["app"] {
					t.Fatalf("minimal 不应生成进阶层配置: %v", names)
				}
				if len(loaded) != 1 || loaded[0] != "database" {
					t.Fatalf("minimal 应仅加载 database，实际 %v", loaded)
				}
			} else {
				for _, name := range allConfigs {
					if !hasConfig[name] {
						t.Fatalf("%s 缺少默认配置模板 config/%s.yaml", tpl, name)
					}
				}
				joined := strings.Join(loaded, ",")
				for _, name := range []string{"database", "log", "auth"} {
					if !strings.Contains(","+joined+",", ","+name+",") {
						t.Fatalf("%s bootstrap 应加载 %s 配置，实际 %v", tpl, name, loaded)
					}
				}
				env := files[".env.example"]
				for _, key := range []string{"METRICS_TOKEN", "RISEGO_AUTH_SECRET", "REDIS_ADDR"} {
					if !strings.Contains(env, key) {
						t.Fatalf("%s .env.example 应说明 %s", tpl, key)
					}
				}
			}
		})
	}
}

func TestMinimalDatabaseConfigLoadsDefaultsAndEnv(t *testing.T) {
	files := renderedFiles(t, TemplateMinimal)
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "database.yaml"), []byte(files["config/database.yaml"]), 0o600); err != nil {
		t.Fatal(err)
	}
	type dbConfig struct {
		DSN      string `yaml:"dsn"`
		MaxConns int    `yaml:"max_conns"`
		MinConns int    `yaml:"min_conns"`
	}
	// 默认配置为注释占位：无需任何变量即可加载为零值（应用以无数据库模式启动），不报错。
	t.Setenv("RISEGO_DATABASE_DSN", "")
	cfg, err := config.Load[dbConfig]("database", config.WithDir(dir))
	if err != nil || cfg.DSN != "" || cfg.MaxConns != 0 || cfg.MinConns != 0 {
		t.Fatalf("minimal 默认 database 配置应可加载为零值: cfg=%+v err=%v", cfg, err)
	}
	// 仅设置环境变量即可提供数据库连接与连接池参数（env 覆盖 YAML）。
	t.Setenv("RISEGO_DATABASE_DSN", "postgres://user:pass@localhost:5432/app?sslmode=disable")
	t.Setenv("RISEGO_DATABASE_MAXCONNS", "12")
	cfg, err = config.Load[dbConfig]("database", config.WithDir(dir))
	if err != nil || cfg.DSN == "" || cfg.MaxConns != 12 || cfg.MinConns != 0 {
		t.Fatalf("minimal 默认配置应支持 env 覆盖: cfg=%+v err=%v", cfg, err)
	}
}

func TestRenderProjectFilesRejectsInvalidInput(t *testing.T) {
	if _, err := renderProjectFiles("", "v1", TemplateMinimal); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空模块应 invalid_argument: %v", err)
	}
	if _, err := renderProjectFiles("example.com/app", "v1", "spa"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未知模板应 invalid_argument: %v", err)
	}
}

var configLoadRe = regexp.MustCompile(`config\.Load\[[A-Za-z0-9_]+\]\("([^"]+)"\)`)

func configLoads(src string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range configLoadRe.FindAllStringSubmatch(src, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}
