// rise 是全局脚手架 CLI（总纲 §12.1）：
// rise new / make:* / version / doctor / docs。
// 应用二进制的内置子命令（serve/migrate/queue:work 等）在 cli 包。
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/scaffold"
	"github.com/spf13/cobra"
)

// Version CLI 版本（唯一版本来源；模板版本与之绑定，发布可用
// `-ldflags "-X main.Version=vX.Y.Z"` 注入，见 .goreleaser.yaml）。
var Version = "v2.1.5"

func main() {
	root := &cobra.Command{
		Use:   "rise",
		Short: "RiseGo Framework 全局脚手架",
	}
	root.AddCommand(versionCmd(), newCmd(), doctorCmd(), docsCmd(), aiSyncCmd())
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
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "new <目录>",
		Short: "生成 Starter 项目（--template minimal|api|web|admin；默认自带 AGENTS.md 与 .agents/skills）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if module == "" {
				module = defaultModuleName(args[0]) // 帮助文本承诺：默认目录名
			}
			if !jsonOut {
				return scaffold.NewProject(args[0], module, Version, template)
			}
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			targetAbs, absErr := filepath.Abs(args[0])
			if absErr != nil {
				return returnJSONError(cmd, absErr)
			}
			before := map[string]string{}
			if _, statErr := os.Stat(targetAbs); statErr == nil {
				before = snapshotTree(targetAbs)
			}
			_, err := captureStdout(func() error {
				return scaffold.NewProject(args[0], module, Version, template)
			})
			if err != nil {
				return returnJSONError(cmd, err)
			}
			created, modified := diffSnapshots(before, snapshotTree(targetAbs))
			tpl := template
			if tpl == "" {
				tpl = scaffold.TemplateMinimal
			}
			return writeJSONOut(cmd, map[string]any{
				"ok":       true,
				"root":     targetAbs,
				"module":   module,
				"version":  Version,
				"template": tpl,
				"files":    created,
				"modified": modified,
			})
		},
	}
	cmd.Flags().StringVar(&module, "module", "", "Go 模块路径（如 github.com/you/myapp；默认取目录名）")
	cmd.Flags().StringVar(&template, "template", scaffold.TemplateMinimal,
		"Starter 模板：minimal（默认，核心层入门）/ api（生产设施：OTEL/Session/Redis/TokenAuth/CSRF/限流/Metrics）/ web（api + 页面）/ admin（web + /admin 页面）")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 输出结果（ok/root/module/template/files 或 ok/error）")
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

func findAppRoot() (string, error) {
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
			return "", errs.NewError("invalid_argument", "未找到 go.mod：请在应用项目内执行命令")
		}
		dir = parent
	}
}

// scanConfigYAML 扫描配置目录实际存在的 *.yaml（不要求七件套齐全）。
func scanConfigYAML(dir string) (names []string, problems []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, []string{dir + " 目录不存在（config.Check 无文件可校验）"}
		}
		return nil, []string{"读取配置目录失败: " + err.Error()}
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
			names = append(names, strings.TrimSuffix(e.Name(), ".yaml"))
		}
	}
	sort.Strings(names)
	return names, nil
}

func makeCommands() []*cobra.Command {
	findRoot := findAppRoot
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
				// minimal 模板默认未装配认证中间件：默认 required 会静默生成全部 401 的路由。
				// 用户未显式传 --auth 时前置拒绝并给出两条显式路径（V2.1.1 评审 P2-4）。
				if !cmd.Flags().Changed("auth") && !authNone && scaffold.ProjectTemplate(root) == scaffold.TemplateMinimal {
					return errs.NewError("invalid_argument",
						fmt.Sprintf("%s: 当前项目为 minimal 模板且未装配认证中间件，默认 --auth=required 将生成全部返回 401 的路由。"+
							"请显式二选一：① 本地原型：%s %s --dir %s --auth=none（生成 //rise:auth=none 标记，doctor --security 告警，禁止生产）；"+
							"② 生产路径：改用 --template api 生成项目并配置 RISEGO_AUTH_SECRET，或明确传 --auth=required 自行装配认证中间件",
							use, use, args[0], dir))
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
	// --json 统一包装所有 make:* 命令：捕获生成器文本日志并用文件快照 diff 产出 created/modified 列表。
	for _, c := range cmds {
		var jsonOut bool
		origRunE := c.RunE
		cmdName := c.Use
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if !jsonOut {
				return origRunE(cmd, args)
			}
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			root, err := findRoot()
			if err != nil {
				return returnJSONError(cmd, err)
			}
			before := snapshotTree(root)
			_, runErr := captureStdout(func() error { return origRunE(cmd, args) })
			if runErr != nil {
				return returnJSONError(cmd, runErr)
			}
			created, modified := diffSnapshots(before, snapshotTree(root))
			return writeJSONOut(cmd, map[string]any{
				"ok":       true,
				"command":  cmdName,
				"root":     root,
				"created":  created,
				"modified": modified,
			})
		}
		c.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 输出生成的文件变更（created/modified）")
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
		jsonOut      bool
	)
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "环境体检：Go 版本/模板版本/DB/Redis/配置/安全/环境",
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if jsonOut {
				cmd.SilenceUsage, cmd.SilenceErrors = true, true
			}
			// 与运行时共用 .env 解析语义（OS 环境变量优先；doctor 各检查统一读取有效环境）。
			restoreEnv := snapshotProcessEnv()
			defer restoreEnv()
			if _, derr := config.LoadDotenv(".env"); derr != nil {
				if jsonOut {
					return returnJSONError(cmd, derr)
				}
				return derr
			}
			type checkItem struct {
				Name   string `json:"name"`
				Status string `json:"status"` // pass / fail / skip / info
				Detail string `json:"detail,omitempty"`
			}
			checks := make([]checkItem, 0, 8)
			failed := 0
			check := func(name string, err error) {
				if err != nil {
					failed++
					checks = append(checks, checkItem{Name: name, Status: "fail", Detail: err.Error()})
					if !jsonOut {
						_, _ = fmt.Fprintf(out, "✗ %s: %v\n", name, err)
					}
					return
				}
				checks = append(checks, checkItem{Name: name, Status: "pass"})
				if !jsonOut {
					_, _ = fmt.Fprintf(out, "✓ %s\n", name)
				}
			}
			skip := func(name, reason string) {
				checks = append(checks, checkItem{Name: name, Status: "skip", Detail: reason})
				if !jsonOut {
					_, _ = fmt.Fprintf(out, "· %s %s，跳过\n", name, reason)
				}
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
			// go.mod 依赖版本与 CLI/模板版本一致性
			if depVer := scaffold.RiseGoDependencyVersion("."); depVer != "" {
				check("项目依赖 go.mod risego 版本", cmpVersion(depVer, Version))
				if marker := strings.TrimSpace(string(ver)); marker != "" && marker != "unknown" {
					check("go.mod 依赖与 .risego-version 一致", cmpVersion(depVer, marker))
				}
			} else {
				skip("项目依赖 go.mod risego 版本", "go.mod 未声明 github.com/baibanser/risego/v2")
			}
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
			// --config：扫描 config/*.yaml 实际存在文件 + .env 提示（含已知字段严格类型校验）
			if wantConfig {
				names, dirProblems := scanConfigYAML("config")
				problems := append([]string{}, dirProblems...)
				if len(dirProblems) == 0 {
					problems = append(problems, config.Check("config", names...)...)
					problems = append(problems, checkKnownConfigTypes("config", names)...)
				}
				if _, err := os.Stat(".env"); os.IsNotExist(err) {
					if _, err2 := os.Stat(".env.example"); err2 == nil {
						problems = append(problems, "未找到 .env（可从 .env.example 复制）")
					}
				}
				cfgErr := firstProblem(problems)
				check("config (--config)", cfgErr)
				if cfgErr == nil && !jsonOut {
					_, _ = fmt.Fprintln(out, "提示: doctor --config 已按内置模板结构严格校验字段；应用自定义配置类型校验请使用 config:check + ConfigSchemas")
				}
			}
			// --security：.env 权限 + 常见密钥长度 + --auth=none 路由标记（值不打印）
			if wantSecurity {
				check("security (--security)", checkSecurity())
				check("security auth=none (--security)", checkAuthNoneRoutes())
			}
			// --migrate：版本表健康检查
			if wantMigrate {
				w := out
				if jsonOut {
					w = io.Discard
				}
				check("migrations (--migrate)", checkMigrations(w))
			}
			// --environment：信息输出（不作为失败项）
			if wantEnv {
				if jsonOut {
					var buf bytes.Buffer
					printEnvironment(&buf)
					checks = append(checks, checkItem{Name: "environment", Status: "info", Detail: strings.TrimSpace(buf.String())})
				} else {
					printEnvironment(out)
				}
			}
			if jsonOut {
				if err := writeJSONOut(cmd, map[string]any{
					"ok":      failed == 0,
					"version": Version,
					"failed":  failed,
					"checks":  checks,
				}); err != nil {
					return err
				}
				if failed > 0 {
					return errJSONReported
				}
				return nil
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
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 输出体检结果（ok/version/failed/checks，失败仍 exit 1）")
	return cmd
}

// firstProblem 问题清单转首个错误（无问题 → nil）。
func firstProblem(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "; "))
}

func aiSyncCmd() *cobra.Command {
	var force, jsonOut bool
	cmd := &cobra.Command{
		Use:   "ai:sync",
		Short: "同步应用侧 AI 资产（刷新 .agents/skills；缺失时补 AGENTS.md/CLAUDE.md，--force 强制覆盖规则文件）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rootDir, err := findAppRoot()
			if err != nil {
				if jsonOut {
					return returnJSONError(cmd, err)
				}
				return err
			}
			res, err := scaffold.SyncAIContext(rootDir, Version, force)
			if err != nil {
				if jsonOut {
					return returnJSONError(cmd, err)
				}
				return err
			}
			if jsonOut {
				return writeJSONOut(cmd, map[string]any{
					"ok":        true,
					"root":      res.Root,
					"created":   res.Created,
					"updated":   res.Updated,
					"unchanged": res.Unchanged,
					"skipped":   res.Skipped,
				})
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "AI 资产同步完成：新建 %d，更新 %d，未变 %d，跳过（保留本地修改）%d\n",
				len(res.Created), len(res.Updated), len(res.Unchanged), len(res.Skipped))
			if len(res.Skipped) > 0 {
				_, _ = fmt.Fprintf(out, "已跳过（如需用内嵌版本覆盖请加 --force）：%s\n", strings.Join(res.Skipped, ", "))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "强制用内嵌模板覆盖已存在的 AGENTS.md/CLAUDE.md/托管 Skills（覆盖规则文件前写 .bak）")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 输出同步结果（created/updated/unchanged/skipped）")
	return cmd
}

func docsCmd() *cobra.Command {
	var topic string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "docs",
		Short: "定位本机 RiseGo 文档与 Skills 路径（支持 --topic 关键字过滤，--json 结构化输出）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			modDir, ver, err := locateRiseGoModuleDir()
			if err != nil {
				if jsonOut {
					return returnJSONError(cmd, err)
				}
				return err
			}
			// 预置常用主题 → 模块内相对路径（存在才列入）。
			presets := []struct{ Key, Desc, Rel string }{
				{"quickstart", "快速开始（rise new → CRUD → migrate）", "docs/quickstart.md"},
				{"guides", "按任务组织的开发指南", "docs/guides/README.md"},
				{"reference", "参考手册导航", "docs/reference/README.md"},
				{"migration", "弃用、兼容与逃生口总表", "docs/migration/README.md"},
				{"tp51", "ThinkPHP 5.1 迁移对照指南", "docs/migration/tp51-to-risego.md"},
				{"orm", "数据库与 ORM 规范（§0.1 默认路径总表）", "docs/04-数据库与ORM设计规范.md"},
				{"architecture", "总体架构与分层规范", "docs/02-总体架构设计规范.md"},
				{"api", "API 与 HTTP 设计规范", "docs/03-API设计规范.md"},
				{"quality", "测试与质量验收规范", "docs/05-实施与质量验收规范.md"},
				{"queue", "队列投递与可靠性契约", "docs/queue-contract.md"},
				{"ai-context", "AI 上下文入口与使用/贡献分离", "docs/ai-context.md"},
				{"adapters", "边界与外部采用者验证台账", "docs/adopters.md"},
				{"changelog", "版本变更记录（Unreleased 段看最新变化）", "CHANGELOG.md"},
				{"app-skills", "应用侧 16 个编译验证 Skills 源目录（模板内嵌源）", "internal/templates/appskills"},
				{"repo-skills", "框架仓库 Skills 目录", ".agents/skills"},
			}
			type docEntry struct {
				Topic string `json:"topic"`
				Desc  string `json:"desc"`
				Path  string `json:"path"`
			}
			entries := make([]docEntry, 0, len(presets))
			kw := strings.ToLower(strings.TrimSpace(topic))
			for _, p := range presets {
				abs := filepath.Join(modDir, filepath.FromSlash(p.Rel))
				if _, serr := os.Stat(abs); serr != nil {
					continue
				}
				if kw != "" && !strings.Contains(strings.ToLower(p.Key+" "+p.Desc+" "+p.Rel), kw) {
					continue
				}
				entries = append(entries, docEntry{Topic: p.Key, Desc: p.Desc, Path: abs})
			}
			// ADR 文件名关键字搜索（如 --topic ADR-095 或 --topic 限流）。
			if kw != "" {
				adrDir := filepath.Join(modDir, "docs", "adr")
				if list, err := os.ReadDir(adrDir); err == nil {
					for _, de := range list {
						name := de.Name()
						if de.IsDir() || !strings.HasSuffix(name, ".md") {
							continue
						}
						if strings.Contains(strings.ToLower(name), kw) {
							entries = append(entries, docEntry{
								Topic: strings.TrimSuffix(name, ".md"),
								Desc:  "ADR 决策记录",
								Path:  filepath.Join(adrDir, name),
							})
						}
					}
				}
			}
			if jsonOut {
				return writeJSONOut(cmd, map[string]any{
					"ok":         true,
					"version":    ver,
					"module_dir": modDir,
					"topic":      topic,
					"pkg_go_dev": "https://pkg.go.dev/github.com/baibanser/risego/v2",
					"docs":       entries,
				})
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "RiseGo 本地文档（模块版本 %s）\n目录：%s\n在线：https://pkg.go.dev/github.com/baibanser/risego/v2\n", ver, modDir)
			if kw != "" && len(entries) == 0 {
				_, _ = fmt.Fprintf(out, "未找到匹配主题 %q 的预置文档（可加 --json 获取完整路径列表或到 docs/adr 检索）\n", topic)
			}
			for _, e := range entries {
				_, _ = fmt.Fprintf(out, "  %-14s %s\n      %s\n", e.Topic, e.Desc, e.Path)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&topic, "topic", "", "按关键字过滤主题/描述/路径（如 orm、migration、tp51、quickstart）")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "以 JSON 输出文档绝对路径映射")
	return cmd
}

// snapshotProcessEnv 记录当前进程环境，返回恢复函数（doctor 只读体检不永久污染调用进程环境）。
func snapshotProcessEnv() func() {
	snap := make(map[string]string)
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			snap[k] = v
		}
	}
	return func() {
		for _, kv := range os.Environ() {
			k, _, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			if _, existed := snap[k]; !existed {
				_ = os.Unsetenv(k)
			}
		}
		for k, v := range snap {
			_ = os.Setenv(k, v)
		}
	}
}
