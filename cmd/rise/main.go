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

	"github.com/baibanser/risego/config"
	"github.com/baibanser/risego/internal/scaffold"
	"github.com/spf13/cobra"
)

// Version CLI 版本（唯一版本来源；模板版本与之绑定，发布可用
// `-ldflags "-X main.Version=vX.Y.Z"` 注入，见 .goreleaser.yaml）。
var Version = "v1.8.1"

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

var (
	moduleFlag    string
	moduleDirFlag string
)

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
	resolveModule := func(root string) {
		if moduleFlag == "" {
			moduleFlag = readModulePath(root)
		}
	}
	simple := func(use, tmplName string) *cobra.Command {
		return &cobra.Command{
			Use:   use,
			Short: "生成单项骨架（make:" + use + "）",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				root, err := findRoot()
				if err != nil {
					return err
				}
				resolveModule(root)
				return scaffold.MakeSimple(root, moduleFlag, moduleDirFlag, args[0], tmplName)
			},
		}
	}

	cmds := []*cobra.Command{
		simple("make:model", "crud/model.go.tmpl"),
		simple("make:service", "crud/service.go.tmpl"),
		simple("make:controller", "crud/controller.go.tmpl"),
		simple("make:validate", "crud/validate.go.tmpl"),
	}
	mig := &cobra.Command{
		Use:   "make:migration",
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
	cmds = append(cmds, mig)
	var crudFields []string
	var crudUUID bool
	crudCmd := &cobra.Command{
		Use:   "make:crud",
		Short: "一次生成 controller/service/model/validate/migration/测试（支持 --field 字段规格）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := findRoot()
			if err != nil {
				return err
			}
			resolveModule(root)
			return scaffold.MakeCRUDWithOptions(root, moduleFlag, moduleDirFlag, args[0], scaffold.CRUDOptions{UUIDPK: crudUUID}, crudFields...)
		},
	}
	crudCmd.Flags().BoolVar(&crudUUID, "uuid", false, "主键使用 UUID（orm.UUIDModel + WithUUIDPK + t.UUID/gen_random_uuid；默认 int64 自增）")
	crudCmd.Flags().StringArrayVar(&crudFields, "field", nil,
		"字段规格：name:type[:size][:min=N][:default=V][:unique][:nullable][:updatable|no-update][:ref=table.col][:belongs=Struct][:ondelete=action][:onupdate=action]（type: string/text/int/bigint/bool/decimal/uuid/time/jsonb；decimal 可用 name:decimal[:precision[:scale]]，默认 20,2；action 可选 cascade/restrict/set_null/set_default/no_action；nullable 生成可空列并允许 PATCH 显式 null；敏感列默认不进入 PUT/PATCH 更新，可显式 updatable/no-update 覆盖），可重复或用逗号分隔")
	cmds = append(cmds, crudCmd)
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
	for _, c := range cmds {
		if c.Name() == "make:module" {
			continue // 模块标识符由位置参数指定，不注册 --module/--dir，避免默认 api 冲突
		}
		// make:* 通用旗标
		c.Flags().StringVar(&moduleFlag, "module", "", "Go 模块路径（默认读 go.mod）")
		c.Flags().StringVar(&moduleDirFlag, "dir", "api", "模块标识符（落到 app/<dir>；小写字母开头，仅 a-z0-9_）")
	}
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
			// --security：.env 权限 + 常见密钥长度（值不打印）
			if wantSecurity {
				check("security (--security)", checkSecurity())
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
			fmt.Println("在线：https://pkg.go.dev/github.com/baibanser/risego")
		},
	}
}
