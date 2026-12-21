// rise 是全局脚手架 CLI（总纲 §12.1）：
// rise new / make:* / version / doctor / docs。
// 应用二进制的内置子命令（serve/migrate/queue:work 等）在 cli 包。
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/scaffold"
	"github.com/spf13/cobra"
)

// Version CLI 版本（唯一版本来源；模板版本与之绑定，发布可用
// `-ldflags "-X main.Version=vX.Y.Z"` 注入，见 .goreleaser.yaml）。
var Version = "v2.0.2"

func main() {
	root := &cobra.Command{
		Use:   "rise",
		Short: "RiseGo Framework 全局脚手架",
	}
	root.AddCommand(versionCmd(), newCmd(), doctorCmd(), docsCmd())
	for _, c := range makeCommands() {
		root.AddCommand(c)
	}
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "显示 CLI 版本",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println(Version)
		},
	}
}

func newCmd() *cobra.Command {
	var module, template string
	cmd := &cobra.Command{
		Use:   "new <目录>",
		Short: "生成 Starter 项目（--template minimal|api|web|admin）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if module == "" {
				module = defaultModuleName(args[0]) // 帮助文本承诺：默认目录名
			}
			return scaffold.NewProject(args[0], module, Version, template)
		},
	}
	cmd.Flags().StringVar(&module, "module", "", "Go 模块路径（如 github.com/you/myapp；默认取目录名）")
	cmd.Flags().StringVar(&template, "template", scaffold.TemplateMinimal,
		"Starter 模板：minimal（默认，核心层入门）/ api（生产设施：OTEL/Session/Redis/TokenAuth/CSRF/限流/Metrics）/ web（api + 页面）/ admin（web + /admin 页面）")
	return cmd
}

// defaultModuleName 从目标目录名推导 Go 模块路径（--module 缺省时）：
// 小写化，非法字符替换为 -（Go 模块路径段字符集）。
func defaultModuleName(dir string) string {
	base := strings.ToLower(filepath.Base(strings.TrimRight(dir, "/\\")))
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '-'
		}
	}, strings.Trim(base, "-"))
}

func makeCommands() []*cobra.Command {
	findRoot := func() (string, error) {
		dir, err := os.Getwd()
		if err != nil {
			return "", err
		}
		for {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				return dir, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				return "", fmt.Errorf("未找到 go.mod：请在应用项目内执行 make:*")
			}
			dir = parent
		}
	}
	loadModule := func(root, module string) string {
		if module == "" {
			return readModulePath(root)
		}
		return module
	}
	addCommonFlags := func(c *cobra.Command, module, dir *string) {
		c.Flags().StringVar(module, "module", "", "Go 模块路径（默认读 go.mod）")
		c.Flags().StringVar(dir, "dir", "api", "模块标识符（落到 app/<dir>；小写字母开头，仅 a-z0-9_）")
	}
	simple := func(use, tmplName string) *cobra.Command {
		var module, dir string
		cmd := &cobra.Command{
			Use:   use + " <Name>",
			Short: "生成可独立编译的最小骨架（" + use + "；完整 CRUD 请用 make:resource）",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				root, err := findRoot()
				if err != nil {
					return err
				}
				return scaffold.MakeSimple(root, loadModule(root, module), dir, args[0], tmplName)
			},
		}
		addCommonFlags(cmd, &module, &dir)
		return cmd
	}

	cmds := []*cobra.Command{
		simple("make:model", "simple/model.go.tmpl"),
		simple("make:service", "simple/service.go.tmpl"),
		simple("make:controller", "simple/controller.go.tmpl"),
		simple("make:validate", "simple/validate.go.tmpl"),
	}
	var migModule, migDir string
	mig := &cobra.Command{
		Use:   "make:migration <name>",
		Short: "生成迁移骨架",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := findRoot()
			if err != nil {
				return err
			}
			target, err := scaffold.MakeMigration(root, args[0])
			if err != nil {
				return err
			}
			fmt.Println("已生成", target)
			return nil
		},
	}
	addCommonFlags(mig, &migModule, &migDir)
	cmds = append(cmds, mig)

	resourceCmd := func(use, short string) *cobra.Command {
		var module, dir, auth, timestamps string
		var crudUUID bool
		var crudFields []string
		cmd := &cobra.Command{
			Use:   use + " <Name>",
			Short: short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				root, err := findRoot()
				if err != nil {
					return err
				}
				var authNone bool
				switch strings.ToLower(strings.TrimSpace(auth)) {
				case "", "required":
					authNone = false
				case "none":
					authNone = true
				default:
					return errs.NewError("invalid_argument",
						fmt.Sprintf("%s: --auth 仅支持 required|none，得到 %q", use, auth))
				}
				ts := strings.ToLower(strings.TrimSpace(timestamps))
				switch ts {
				case "", "laravel":
					ts = "laravel"
				case "tp51":
				default:
					return errs.NewError("invalid_argument",
						fmt.Sprintf("%s: --timestamps 仅支持 laravel|tp51，得到 %q", use, timestamps))
				}
				return scaffold.MakeCRUDWithOptions(root, loadModule(root, module), dir, args[0],
					scaffold.CRUDOptions{UUIDPK: crudUUID, AuthNone: authNone, Timestamps: ts}, crudFields...)
			},
		}
		addCommonFlags(cmd, &module, &dir)
		cmd.Flags().BoolVar(&crudUUID, "uuid", false, "主键使用 UUID（orm.UUIDModel + WithUUIDPK + t.UUID/gen_random_uuid；默认 int64 自增）")
		cmd.Flags().StringArrayVar(&crudFields, "field", nil,
			"字段规格：name:type[:size][:min=N][:default=V][:unique][:nullable][:updatable|no-update][:ref=table.col][:belongs=Struct][:ondelete=action][:onupdate=action]（type: string/text/int/bigint/bool/decimal/uuid/time/jsonb；decimal 可用 name:decimal[:precision[:scale]]，默认 20,2；action 可选 cascade/restrict/set_null/set_default/no_action；nullable 生成可空列并允许 PATCH 显式 null；敏感列默认不进入 PUT/PATCH 更新，可显式 updatable/no-update 覆盖），可重复或用逗号分隔")
		cmd.Flags().StringVar(&auth, "auth", "required",
			"路由认证模式：required（默认，显式注入认证包装）/ none（仅本地学习/原型，生成路由不接收认证包装并带 //rise:auth=none 标记，doctor --security 告警）")
		cmd.Flags().StringVar(&timestamps, "timestamps", "laravel",
			"时间戳列预设：laravel（默认 created_at/updated_at/deleted_at）/ tp51（create_time/update_time/delete_time）")
		return cmd
	}
	cmds = append(cmds,
		resourceCmd("make:resource", "生成资源 CRUD（controller/service/model/validate/migration/routes/测试；--field/--uuid/--auth/--timestamps）"),
		resourceCmd("make:crud", "生成资源 CRUD 的兼容别名（与 make:resource 共享实现；新项目请使用 make:resource）"),
	)

	moduleCmd := &cobra.Command{
		Use:   "make:module <module>",
		Short: "创建标准模块骨架（controller/service/model/validate/routes）且不修改 bootstrap",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := findRoot()
			if err != nil {
				return err
			}
			return scaffold.MakeModule(root, args[0])
		},
	}
	cmds = append(cmds, moduleCmd)

	commandCmd := &cobra.Command{
		Use:   "make:command <name>",
		Short: "生成应用自定义命令（app/command/<name>.go，*cobra.Command 构造函数并登记 commands.All()）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := findRoot()
			if err != nil {
				return err
			}
			return scaffold.MakeCommand(root, args[0])
		},
	}
	middlewareCmd := &cobra.Command{
		Use:   "make:middleware <name>",
		Short: "生成应用自定义中间件（app/http/middleware/<name>.go，func(next risego.Handler) risego.Handler）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := findRoot()
			if err != nil {
				return err
			}
			return scaffold.MakeMiddleware(root, args[0])
		},
	}
	cmds = append(cmds, commandCmd, middlewareCmd)
	return cmds
}

func readModulePath(root string) string {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // root 为向上查找到的受控项目根目录
	if err != nil {
		return "myapp"
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	return "myapp"
}

func doctorCmd() *cobra.Command {
	var (
		wantDB       bool
		wantRedis    bool
		wantConfig   bool
		wantSecurity bool
		wantMigrate  bool
		wantEnv      bool
	)
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "环境体检：Go 版本/模板版本/DB/Redis/配置/安全/环境",
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			failed := 0
			check := func(name string, err error) {
				if err != nil {
					failed++
					_, _ = fmt.Fprintf(out, "✗ %s: %v\n", name, err)
					return
				}
				_, _ = fmt.Fprintf(out, "✓ %s\n", name)
			}
			skip := func(name, reason string) {
				_, _ = fmt.Fprintf(out, "· %s %s，跳过\n", name, reason)
			}
			// Go 版本 ≥1.27（DEV-001：v1.3.3 起统一 1.27）
			if goOut, err := exec.Command("go", "version").Output(); err != nil {
				check("go version", err)
			} else {
				v := strings.Fields(string(goOut))
				vv := ""
				if len(v) >= 3 {
					vv = strings.TrimPrefix(v[2], "go")
				}
				check("go >= 1.27 ("+vv+")", versionAtLeast(vv, "1.27"))
			}
			// 模板版本绑定
			ver, _ := os.ReadFile(".risego-version")
			check("模板版本 .risego-version", cmpVersion(strings.TrimSpace(string(ver)), Version))
			// 模块注册表与 app/<module>/module.go 一致性（RG20-038/ADR-079）
			check("模块注册表", checkModuleRegistry())
			// DB：--database 强制执行（缺失即失败）；未传 flag 时 env 有则查
			dsn := databaseDSNFromEnv()
			switch {
			case wantDB && dsn == "":
				check("PostgreSQL (--database)", errors.New("RISEGO_DATABASE_DSN/RISEGO_DSN 未设置"))
			case wantDB:
				check("PostgreSQL (--database)", pingDB(dsn))
			case dsn != "":
				check("PostgreSQL", pingDB(dsn))
			default:
				skip("PostgreSQL", "未配置 RISEGO_DATABASE_DSN/RISEGO_DSN")
			}
			// Redis：同上（REDIS_ADDR）
			addr := os.Getenv("REDIS_ADDR")
			switch {
			case wantRedis && addr == "":
				check("Redis (--redis)", errors.New("REDIS_ADDR 未设置"))
			case wantRedis:
				check("Redis (--redis)", pingRedis(addr))
			case addr != "":
				check("Redis", pingRedis(addr))
			default:
				skip("Redis", "未配置 REDIS_ADDR")
			}
			// --config：config/*.yaml 七件套 + .env 提示（含已知字段严格类型校验）
			if wantConfig {
				names := []string{"app", "database", "cache",
					"queue", "log", "session", "auth"}
				problems := config.Check("config", names...)
				problems = append(problems, checkKnownConfigTypes("config", names)...)
				if _, err := os.Stat(".env"); os.IsNotExist(err) {
					if _, err2 := os.Stat(".env.example"); err2 == nil {
						problems = append(problems, "未找到 .env（可从 .env.example 复制）")
					}
				}
				cfgErr := firstProblem(problems)
				check("config (--config)", cfgErr)
				if cfgErr == nil {
					_, _ = fmt.Fprintln(out, "提示: doctor --config 已按内置模板结构严格校验字段；应用自定义配置类型校验请使用 config:check + ConfigSchemas")
				}
			}
			// --security：.env 权限 + 常见密钥长度 + --auth=none 路由标记（值不打印）
			if wantSecurity {
				check("security (--security)", checkSecurity())
				check("security auth=none (--security)", checkAuthNoneRoutes())
			}
			// --migrate：版本表健康检查（表存在 + 已应用行数/最近 batch——
			// 完整 per-migration 状态由应用侧 migrate:status 提供，ADR-020）
			if wantMigrate {
				check("migrations (--migrate)", checkMigrations(out))
			}
			// --environment：信息输出（不作为失败项）
			if wantEnv {
				printEnvironment(out)
			}
			if failed > 0 {
				return fmt.Errorf("doctor: %d 项未通过", failed)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&wantDB, "database", false, "强制检查 PostgreSQL 连通性（RISEGO_DATABASE_DSN 优先，兼容 RISEGO_DSN，缺失即失败）")
	cmd.Flags().BoolVar(&wantRedis, "redis", false, "强制检查 Redis 连通性（REDIS_ADDR，缺失即失败）")
	cmd.Flags().BoolVar(&wantConfig, "config", false, "检查 config/*.yaml 七件套与 .env 提示")
	cmd.Flags().BoolVar(&wantSecurity, "security", false, "检查 .env 权限与常见密钥长度（值不打印）")
	cmd.Flags().BoolVar(&wantMigrate, "migrate", false, "检查迁移版本表健康（需 RISEGO_DATABASE_DSN 或 RISEGO_DSN）")
	cmd.Flags().BoolVar(&wantEnv, "environment", false, "输出 Go/OS/arch 与 .env 键清单（信息项）")
	return cmd
}

// firstProblem 问题清单转首个错误（无问题 → nil）。
func firstProblem(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "; "))
}

func docsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "docs",
		Short: "打开文档索引",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println("文档仓库：risego/docs（01–06 + ADR）")
			fmt.Println("在线：https://pkg.go.dev/github.com/baibanser/risego/v2")
		},
	}
}
