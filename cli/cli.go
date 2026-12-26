// Package cli 是应用二进制的内置子命令（D14）：
// serve / migrate* / queue:work / schedule:run / route:list / config:check / db:seed。
// 全局脚手架命令（rise new/make:*）在 cmd/rise，二者职责分离（总纲 §12.1）。
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/queue"
	"github.com/baibanser/risego/v2/schedule"
	"github.com/spf13/cobra"
)

// CheckEnv 校验必需环境变量与密钥强度（S20；值不打印），返回问题清单。
// config:check 与 rise doctor --config 共用（v1.4.0 A3）。
func CheckEnv(required []string, secrets map[string]int) []string {
	var problems []string
	for _, k := range required {
		if os.Getenv(k) == "" {
			problems = append(problems, "缺少环境变量 "+k)
		}
	}
	for k, minLen := range secrets {
		v := os.Getenv(k)
		if v == "" {
			problems = append(problems, "缺少密钥 "+k)
			continue
		}
		if len(v) < minLen {
			problems = append(problems,
				fmt.Sprintf("密钥 %s 强度不足：长度 %d < %d", k, len(v), minLen))
		}
	}
	return problems
}

// Options 装配内置子命令所需的运行时组件。
// 全部可选：未注入的组件对应命令执行时报错提示（显式优于隐式，D03）。
type Options struct {
	App           *risego.App                     // serve/route:list 必需
	DB            *database.DB                    // migrate*/db:seed
	Migrations    []migrate.Migration             // migrate*
	Worker        *queue.Worker                   // queue:work
	Scheduler     *schedule.Runner                // schedule:run
	RequiredEnv   []string                        // config:check 校验的环境变量
	SecretEnv     map[string]int                  // config:check 校验密钥：变量名 → 最小长度（S20）
	ConfigDir     string                          // config:check 校验的配置目录（非空时逐 yaml 校验）
	ConfigSchemas []config.Schema                 // config:check 显式类型化配置校验扩展（ADR-025）
	Seeder        func(ctx context.Context) error // db:seed
	Logger        *slog.Logger
	// Commands 应用自定义命令（RG20-038/ADR-079）：NewRootCommand 追加注册到内置命令树；
	// nil 或与内置/其他自定义命令重名在 NewRootCommand 构造期 panic（显式配置错误）。
	Commands []*cobra.Command
}

// Execute 构建并执行应用命令行（阻塞至命令结束）。
func Execute(o Options) error {
	root := NewRootCommand(o)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return root.ExecuteContext(ctx)
}

// writeCommandJSON 写机器可读结果（ok:true 统一信封由调用方组装）。
func writeCommandJSON(cmd *cobra.Command, payload map[string]any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetEscapeHTML(false)
	return enc.Encode(payload)
}

// jsonErrorPayload 组装统一错误信封（*errs.Error 携带 code/status/meta）。
func jsonErrorPayload(err error) map[string]any {
	payload := map[string]any{"ok": false, "error": err.Error()}
	var ee *errs.Error
	if errors.As(err, &ee) {
		payload = map[string]any{
			"ok":     false,
			"error":  ee.Message,
			"code":   ee.Code,
			"status": ee.Status,
		}
		if len(ee.Meta) > 0 {
			payload["meta"] = ee.Meta
		}
	}
	return payload
}

// writeCommandJSONError 写错误 JSON 并静默 cobra 文本错误（返回原错误驱动非零退出）。
func writeCommandJSONError(cmd *cobra.Command, err error) error {
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	_ = writeCommandJSON(cmd, jsonErrorPayload(err))
	return err
}

// existingConfigNames 扫描配置目录中实际存在的 *.yaml（不要求七件套齐全）。
func existingConfigNames(dir string) (names []string, problems []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, []string{dir + " 配置目录不存在"}
		}
		return nil, []string{fmt.Sprintf("读取配置目录 %s 失败: %v", dir, err)}
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".yaml"))
	}
	sort.Strings(names)
	return names, nil
}

// NewRootCommand 构建应用命令树（测试可复用）。
func NewRootCommand(o Options) *cobra.Command {
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	root := &cobra.Command{
		Use:   "app",
		Short: "RiseGo 应用二进制（内置子命令，D14）",
	}
	requireDB := func(cmd *cobra.Command, args []string) error {
		if o.DB == nil || o.Migrations == nil {
			return errs.NewError("internal_error",
				"该命令需要数据库与迁移清单：当前未连接数据库。"+
					"请检查 config/database.yaml 的 dsn 或环境变量 RISEGO_DATABASE_DSN"+
					"（应用启动时自动加载 .env，确认未被 RISEGO_NO_DOTENV 禁用），"+
					"并确认 bootstrap 已通过 cli.Options 注入 DB 与 Migrations")
		}
		return nil
	}

	root.AddCommand(&cobra.Command{
		Use:   "serve",
		Short: "启动 HTTP 服务",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.App == nil {
				return errs.NewError("internal_error", "serve 需要 cli.Options.App")
			}
			return o.App.Run()
		},
	})

	var routeListJSON bool
	routeListCmd := &cobra.Command{
		Use:   "route:list",
		Short: "列出全部已注册路由（--json 输出机器可读结构）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.App == nil {
				err := errs.NewError("internal_error", "route:list 需要 cli.Options.App")
				if routeListJSON {
					cmd.SilenceUsage, cmd.SilenceErrors = true, true
					enc := json.NewEncoder(cmd.OutOrStdout())
					enc.SetEscapeHTML(false)
					_ = enc.Encode(map[string]any{
						"ok":     false,
						"error":  "route:list 需要 cli.Options.App",
						"code":   "internal_error",
						"status": 500,
					})
				}
				return err
			}
			w := cmd.OutOrStdout()
			if routeListJSON {
				type routeItem struct {
					Method          string `json:"method"`
					Pattern         string `json:"pattern"`
					Name            string `json:"name"`
					RouteName       string `json:"route_name"`
					MiddlewareCount int    `json:"middleware_count"`
				}
				infos := o.App.RouteList()
				items := make([]routeItem, 0, len(infos))
				for _, r := range infos {
					items = append(items, routeItem{
						Method: r.Method, Pattern: r.Pattern, Name: r.Name,
						RouteName: r.RouteName, MiddlewareCount: r.MiddlewareCount,
					})
				}
				enc := json.NewEncoder(w)
				enc.SetEscapeHTML(false)
				return enc.Encode(map[string]any{"ok": true, "count": len(items), "routes": items})
			}
			for _, r := range o.App.RouteList() {
				var tags []string
				if r.Name != "" {
					tags = append(tags, r.Name)
				}
				if r.RouteName != "" {
					tags = append(tags, "name="+r.RouteName)
				}
				if r.MiddlewareCount > 0 {
					tags = append(tags, fmt.Sprintf("middleware=%d", r.MiddlewareCount))
				}
				if len(tags) > 0 {
					_, _ = fmt.Fprintf(w, "%-7s %-32s # %s\n", r.Method, r.Pattern, strings.Join(tags, " "))
				} else {
					_, _ = fmt.Fprintf(w, "%-7s %s\n", r.Method, r.Pattern)
				}
			}
			return nil
		},
	}
	routeListCmd.Flags().BoolVar(&routeListJSON, "json", false, "以 JSON 输出路由列表（count/routes）")
	root.AddCommand(routeListCmd)

	var viewDump, viewCheckJSON bool
	viewCheck := &cobra.Command{
		Use:   "view:check",
		Short: "校验模板系统（编译全部模板与依赖/命名冲突；--json 机器可读）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.App == nil {
				err := errs.NewError("internal_error", "view:check 需要 cli.Options.App")
				if viewCheckJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			vm := o.App.ViewManager()
			w := cmd.OutOrStdout()
			if vm == nil {
				if viewCheckJSON {
					return writeCommandJSON(cmd, map[string]any{"ok": true, "enabled": false, "count": 0, "templates": []any{}})
				}
				_, _ = fmt.Fprintln(w, "view:check 跳过：未启用模板系统")
				return nil
			}
			if err := vm.Check(); err != nil {
				if viewCheckJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			infos := vm.Templates()
			if viewCheckJSON {
				items := make([]map[string]any, 0, len(infos))
				for _, in := range infos {
					items = append(items, map[string]any{"name": in.Name, "file": in.File, "dependencies": in.Dependencies})
				}
				return writeCommandJSON(cmd, map[string]any{"ok": true, "enabled": true, "count": len(infos), "templates": items})
			}
			_, _ = fmt.Fprintf(w, "view:check 通过（%d 个模板）\n", len(infos))
			if viewDump {
				for _, in := range infos {
					src, _ := vm.Compiled(in.Name)
					_, _ = fmt.Fprintf(w, "\n--- %s (%s) ---\n%s\n", in.Name, in.File, src)
				}
			}
			return nil
		},
	}
	viewCheck.Flags().BoolVar(&viewDump, "dump", false, "输出编译产物（排障）")
	viewCheck.Flags().BoolVar(&viewCheckJSON, "json", false, "以 JSON 输出模板校验结果（ok/enabled/count/templates）")
	root.AddCommand(viewCheck)

	var viewTree, viewListJSON bool
	viewList := &cobra.Command{
		Use:   "view:list",
		Short: "列出模板注册键与依赖关系（--json 机器可读）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.App == nil {
				err := errs.NewError("internal_error", "view:list 需要 cli.Options.App")
				if viewListJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			vm := o.App.ViewManager()
			w := cmd.OutOrStdout()
			if vm == nil {
				if viewListJSON {
					return writeCommandJSON(cmd, map[string]any{"ok": true, "enabled": false, "count": 0, "templates": []any{}})
				}
				_, _ = fmt.Fprintln(w, "未启用模板系统")
				return nil
			}
			infos := vm.Templates()
			if viewListJSON {
				items := make([]map[string]any, 0, len(infos))
				for _, in := range infos {
					deps := in.Dependencies
					if deps == nil {
						deps = []string{}
					}
					items = append(items, map[string]any{
						"name": in.Name, "alias": in.Alias, "file": in.File, "dependencies": deps,
					})
				}
				return writeCommandJSON(cmd, map[string]any{"ok": true, "enabled": true, "count": len(infos), "templates": items})
			}
			byFile := make(map[string]int, len(infos))
			for i, in := range infos {
				byFile[in.File] = i
			}
			var printDep func(file string, depth int, seen map[string]bool)
			printDep = func(file string, depth int, seen map[string]bool) {
				indent := strings.Repeat("  ", depth)
				if seen[file] {
					_, _ = fmt.Fprintf(w, "%s%s (cycle)\n", indent, file)
					return
				}
				_, _ = fmt.Fprintf(w, "%s%s\n", indent, file)
				idx, ok := byFile[file]
				if !ok {
					return
				}
				seen[file] = true
				for _, dep := range infos[idx].Dependencies {
					printDep(dep, depth+1, seen)
				}
				delete(seen, file)
			}
			for _, in := range infos {
				if viewTree {
					_, _ = fmt.Fprintf(w, "%s (%s) %s\n", in.Name, in.Alias, in.File)
					seen := map[string]bool{in.File: true}
					for _, dep := range in.Dependencies {
						printDep(dep, 1, seen)
					}
					continue
				}
				if len(in.Dependencies) > 0 {
					_, _ = fmt.Fprintf(w, "%-24s %-28s %s  deps: %s\n",
						in.Name, in.Alias, in.File, strings.Join(in.Dependencies, ", "))
				} else {
					_, _ = fmt.Fprintf(w, "%-24s %-28s %s\n", in.Name, in.Alias, in.File)
				}
			}
			return nil
		},
	}
	viewList.Flags().BoolVar(&viewTree, "tree", false, "按依赖树展示")
	viewList.Flags().BoolVar(&viewListJSON, "json", false, "以 JSON 输出模板列表（ok/enabled/count/templates）")
	root.AddCommand(viewList)

	var configCheckJSON bool
	configCheckCmd := &cobra.Command{
		Use:   "config:check",
		Short: "校验环境变量/密钥强度 + 配置 YAML 语法/存在性（可选类型化 Schema；--json 机器可读）",
		Long: "config:check 校验必需环境变量与密钥强度；ConfigDir 非空时扫描该目录实际存在的 *.yaml 校验语法" +
			"（不要求七件套齐全；config.Check 不做 typed required 校验）；经 Options.ConfigSchemas 可追加显式类型化校验。",
		RunE: func(cmd *cobra.Command, args []string) error {
			// 与运行时共用 .env 解析语义（OS 环境变量优先，已存在不覆盖）；命令结束恢复测试进程环境。
			restoreEnv := snapshotProcessEnv()
			defer restoreEnv()
			if _, derr := config.LoadDotenv(".env"); derr != nil {
				if configCheckJSON {
					return writeCommandJSONError(cmd, derr)
				}
				return derr
			}
			// S20 校验经 CheckEnv（v1.4.0 A3：与 rise doctor --config 共用）
			problems := CheckEnv(o.RequiredEnv, o.SecretEnv)
			// .env 提示（存在 .env.example 但缺 .env → 警告不阻断）
			if _, err := os.Stat(".env"); os.IsNotExist(err) {
				if _, err2 := os.Stat(".env.example"); err2 == nil && !configCheckJSON {
					_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "警告: 未找到 .env（可从 .env.example 复制）")
				}
			}
			// D16：配置目录 yaml 校验（ConfigDir 非空时扫描实际存在的 *.yaml）
			var yamlNames []string
			if o.ConfigDir != "" {
				names, dirProblems := existingConfigNames(o.ConfigDir)
				yamlNames = names
				problems = append(problems, dirProblems...)
				if len(dirProblems) == 0 {
					problems = append(problems, config.CheckWithSchemas(o.ConfigDir, names, o.ConfigSchemas...)...)
				}
			}
			schemaN := 0
			for _, sc := range o.ConfigSchemas {
				if sc.Validate != nil {
					schemaN++
				}
			}
			if len(problems) > 0 {
				err := errs.NewError("invalid_argument", "config:check 未通过: "+strings.Join(problems, "; "))
				if configCheckJSON {
					payload := jsonErrorPayload(err)
					payload["problems"] = problems
					if o.ConfigDir != "" {
						payload["yaml_files"] = yamlNames
					}
					cmd.SilenceUsage, cmd.SilenceErrors = true, true
					_ = writeCommandJSON(cmd, payload)
					return err
				}
				return err
			}
			if configCheckJSON {
				if yamlNames == nil {
					yamlNames = []string{}
				}
				return writeCommandJSON(cmd, map[string]any{
					"ok":         true,
					"config_dir": o.ConfigDir,
					"yaml_files": yamlNames,
					"schemas":    schemaN,
				})
			}
			switch {
			case o.ConfigDir == "":
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "config:check 通过（环境变量/密钥）")
			case schemaN == 0:
				_, _ = fmt.Fprintln(cmd.OutOrStdout(),
					"config:check 通过（YAML 语法/存在性；未注册类型化 Schema，不代表 typed 配置有效）")
			default:
				_, _ = fmt.Fprintf(cmd.OutOrStdout(),
					"config:check 通过（YAML 语法/存在性 + %d 个类型化 Schema）\n", schemaN)
			}
			return nil
		},
	}
	configCheckCmd.Flags().BoolVar(&configCheckJSON, "json", false, "以 JSON 输出校验结果（ok/config_dir/yaml_files/schemas 或 ok/error/code/problems）")
	root.AddCommand(configCheckCmd)

	var migrateAllowDestructive bool
	migrateCmd := &cobra.Command{
		Use:               "migrate",
		Short:             "执行未应用的迁移",
		PersistentPreRunE: requireDB,
		RunE: func(cmd *cobra.Command, args []string) error {
			var opts []migrate.Option
			if migrateAllowDestructive {
				opts = append(opts, migrate.AllowDestructive())
			}
			return migrate.NewRunner(o.DB, logger).Migrate(cmd.Context(), o.Migrations, opts...)
		},
	}
	migrateCmd.Flags().BoolVar(&migrateAllowDestructive, "allow-destructive", false, "允许执行名称含 _destructive 的迁移（文档 04 §8.4）")
	root.AddCommand(migrateCmd)

	var step int
	var rollbackAllowLegacyChecksum bool
	rollbackCmd := &cobra.Command{
		Use:               "migrate:rollback",
		Short:             "回滚最近批次的迁移",
		PersistentPreRunE: requireDB,
		RunE: func(cmd *cobra.Command, args []string) error {
			var opts []migrate.Option
			if rollbackAllowLegacyChecksum {
				opts = append(opts, migrate.AllowLegacyChecksum())
			}
			return migrate.NewRunner(o.DB, logger).RollbackWithOptions(cmd.Context(), o.Migrations, step, opts...)
		},
	}
	rollbackCmd.Flags().IntVar(&step, "step", 1, "回滚批次数")
	rollbackCmd.Flags().BoolVar(&rollbackAllowLegacyChecksum, "allow-legacy-checksum", false, "允许回滚仅含旧版 Up checksum 的已应用迁移（存在 Down 无法校验风险）")
	root.AddCommand(rollbackCmd)

	var migrateStatusJSON bool
	migrateStatusCmd := &cobra.Command{
		Use:   "migrate:status",
		Short: "查看迁移状态（--json 机器可读）",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if err := requireDB(cmd, args); err != nil {
				if migrateStatusJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			rows, err := migrate.NewRunner(o.DB, logger).Status(cmd.Context(), o.Migrations)
			if err != nil {
				if migrateStatusJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			if migrateStatusJSON {
				items := make([]map[string]any, 0, len(rows))
				for _, r := range rows {
					items = append(items, map[string]any{
						"name": r.Name, "applied": r.Applied, "batch": r.Batch, "applied_at": r.AppliedAt,
					})
				}
				return writeCommandJSON(cmd, map[string]any{"ok": true, "count": len(items), "migrations": items})
			}
			for _, r := range rows {
				state := "pending"
				if r.Applied {
					state = fmt.Sprintf("applied (batch %d, %s)", r.Batch, r.AppliedAt)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-40s %s\n", r.Name, state)
			}
			return nil
		},
	}
	migrateStatusCmd.Flags().BoolVar(&migrateStatusJSON, "json", false, "以 JSON 输出迁移状态（ok/count/migrations）")
	root.AddCommand(migrateStatusCmd)

	var force bool
	var freshAllowDestructive bool
	var freshAllowLegacyChecksum bool
	freshCmd := &cobra.Command{
		Use:               "migrate:fresh",
		Short:             "回滚全部迁移并重新执行（生产 MUST 拒绝除非 --force）",
		PersistentPreRunE: requireDB,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !force {
				fmt.Println("migrate:fresh 为破坏性操作；生产环境必须显式 --force（文档 04 §8）")
				return errs.NewError("conflict", "migrate:fresh 需要 --force")
			}
			var opts []migrate.Option
			if freshAllowDestructive {
				opts = append(opts, migrate.AllowDestructive())
			}
			if freshAllowLegacyChecksum {
				opts = append(opts, migrate.AllowLegacyChecksum())
			}
			return migrate.NewRunner(o.DB, logger).FreshWithOptions(cmd.Context(), o.Migrations, opts...)
		},
	}
	freshCmd.Flags().BoolVar(&force, "force", false, "确认执行破坏性回滚")
	freshCmd.Flags().BoolVar(&freshAllowDestructive, "allow-destructive", false, "允许执行待应用的 _destructive 迁移（文档 04 §8.4）")
	freshCmd.Flags().BoolVar(&freshAllowLegacyChecksum, "allow-legacy-checksum", false, "允许回滚仅含旧版 Up checksum 的已应用迁移（存在 Down 无法校验风险）")
	root.AddCommand(freshCmd)

	var queueWorkOnce bool
	queueWorkCmd := &cobra.Command{
		Use:   "queue:work",
		Short: "启动队列消费进程",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.Worker == nil {
				return errs.NewError("internal_error", "queue:work 需要 cli.Options.Worker")
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			if queueWorkOnce {
				return o.Worker.RunOnce(ctx)
			}
			return o.Worker.Run(ctx)
		},
	}
	queueWorkCmd.Flags().BoolVar(&queueWorkOnce, "once", false, "执行一轮认领/消费后退出（脚本/运维巡检）")
	root.AddCommand(queueWorkCmd)

	var queueFailedJSON bool
	queueFailedCmd := &cobra.Command{
		Use:   "queue:failed",
		Short: "列出归档的失败任务（--json 机器可读）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.Worker == nil {
				err := errs.NewError("internal_error", "queue:failed 需要 cli.Options.Worker")
				if queueFailedJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			limit, _ := cmd.Flags().GetInt("limit")
			items, err := o.Worker.Failed(cmd.Context(), limit)
			if err != nil {
				if queueFailedJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			if queueFailedJSON {
				jobs := make([]map[string]any, 0, len(items))
				for _, f := range items {
					jobs = append(jobs, map[string]any{
						"id": f.ID, "name": f.Name, "error": f.Error, "max_attempts": f.MaxAttempts,
						"priority": f.Priority, "trace_id": f.TraceID, "failed_at": f.FailedAt,
					})
				}
				return writeCommandJSON(cmd, map[string]any{"ok": true, "count": len(jobs), "jobs": jobs})
			}
			for _, f := range items {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\tmax_attempts=%d\tpriority=%d\ttrace=%s\terror=%s\n",
					f.ID, f.Name, f.MaxAttempts, f.Priority, f.TraceID, f.Error); err != nil {
					return err
				}
			}
			return nil
		},
	}
	queueFailedCmd.Flags().Int("limit", 20, "最多返回的失败任务数")
	queueFailedCmd.Flags().BoolVar(&queueFailedJSON, "json", false, "以 JSON 输出失败任务（ok/count/jobs）")
	root.AddCommand(queueFailedCmd)

	var queueRetryJSON bool
	queueRetryCmd := &cobra.Command{
		Use:   "queue:retry <id> [id...]",
		Short: "重投失败任务（原子恢复元数据；--json 机器可读）",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.Worker == nil {
				err := errs.NewError("internal_error", "queue:retry 需要 cli.Options.Worker")
				if queueRetryJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			n, err := o.Worker.RetryFailed(cmd.Context(), args)
			if err != nil {
				if queueRetryJSON {
					return writeCommandJSONError(cmd, err)
				}
				return err
			}
			if queueRetryJSON {
				return writeCommandJSON(cmd, map[string]any{"ok": true, "requeued": n})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "requeued %d\n", n)
			return err
		},
	}
	queueRetryCmd.Flags().BoolVar(&queueRetryJSON, "json", false, "以 JSON 输出重投结果（ok/requeued）")
	root.AddCommand(queueRetryCmd)

	var scheduleOnce bool
	scheduleCmd := &cobra.Command{
		Use:   "schedule:run",
		Short: "启动调度器常驻进程",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.Scheduler == nil {
				return errs.NewError("internal_error", "schedule:run 需要 cli.Options.Scheduler")
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			if scheduleOnce {
				return o.Scheduler.RunOnce(ctx)
			}
			return o.Scheduler.Run(ctx)
		},
	}
	scheduleCmd.Flags().BoolVar(&scheduleOnce, "once", false, "执行一轮 tick 调度后退出（运维巡检）")
	root.AddCommand(scheduleCmd)

	root.AddCommand(&cobra.Command{
		Use:   "db:seed",
		Short: "填充种子数据",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.Seeder == nil {
				return errs.NewError("internal_error", "db:seed 需要 cli.Options.Seeder")
			}
			return o.Seeder(cmd.Context())
		},
	})

	seenCmd := make(map[string]bool, len(root.Commands())+len(o.Commands))
	for _, c := range root.Commands() {
		seenCmd[c.Name()] = true
	}
	for _, c := range o.Commands {
		if c == nil {
			panic("cli: Options.Commands 不能包含 nil 命令")
		}
		name := c.Name()
		if seenCmd[name] {
			panic(fmt.Sprintf("cli: 自定义命令 %q 与已注册命令重名", name))
		}
		seenCmd[name] = true
		root.AddCommand(c)
	}

	return root
}

// snapshotProcessEnv 记录当前进程环境，返回恢复函数（避免 cli 库级调用/测试受 .env 加载污染）。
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
