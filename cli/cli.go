// Package cli 是应用二进制的内置子命令（D14）：
// serve / migrate* / queue:work / schedule:run / route:list / config:check / db:seed。
// 全局脚手架命令（rise new/make:*）在 cmd/rise，二者职责分离（总纲 §12.1）。
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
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
				"该命令需要数据库与迁移清单：请在 bootstrap 中经 cli.Options 注入 DB 与 Migrations")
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

	var viewDump bool
	viewCheck := &cobra.Command{
		Use:   "view:check",
		Short: "校验模板系统（编译全部模板与依赖/命名冲突）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.App == nil {
				return errs.NewError("internal_error", "view:check 需要 cli.Options.App")
			}
			vm := o.App.ViewManager()
			w := cmd.OutOrStdout()
			if vm == nil {
				_, _ = fmt.Fprintln(w, "view:check 跳过：未启用模板系统")
				return nil
			}
			if err := vm.Check(); err != nil {
				return err
			}
			infos := vm.Templates()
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
	root.AddCommand(viewCheck)

	var viewTree bool
	viewList := &cobra.Command{
		Use:   "view:list",
		Short: "列出模板注册键与依赖关系",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.App == nil {
				return errs.NewError("internal_error", "view:list 需要 cli.Options.App")
			}
			vm := o.App.ViewManager()
			w := cmd.OutOrStdout()
			if vm == nil {
				_, _ = fmt.Fprintln(w, "未启用模板系统")
				return nil
			}
			infos := vm.Templates()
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
	root.AddCommand(viewList)

	root.AddCommand(&cobra.Command{
		Use:   "config:check",
		Short: "校验环境变量/密钥强度 + 配置 YAML 语法/存在性（可选类型化 Schema）",
		Long: "config:check 校验必需环境变量与密钥强度；ConfigDir 非空时校验 7 份 YAML 的语法与存在性" +
			"（config.Check 不做 typed required 校验）；经 Options.ConfigSchemas 可追加显式类型化校验。",
		RunE: func(cmd *cobra.Command, args []string) error {
			// S20 校验经 CheckEnv（v1.4.0 A3：与 rise doctor --config 共用）
			problems := CheckEnv(o.RequiredEnv, o.SecretEnv)
			// .env 提示（存在 .env.example 但缺 .env → 警告不阻断）
			if _, err := os.Stat(".env"); os.IsNotExist(err) {
				if _, err2 := os.Stat(".env.example"); err2 == nil {
					_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "警告: 未找到 .env（可从 .env.example 复制）")
				}
			}
			// D16：配置目录 yaml 校验（config.Check，ConfigDir 非空时启用）
			if o.ConfigDir != "" {
				problems = append(problems, config.CheckWithSchemas(o.ConfigDir,
					[]string{"app", "database", "cache", "queue", "log", "session", "auth"},
					o.ConfigSchemas...)...)
			}
			if len(problems) > 0 {
				return errs.NewError("invalid_argument", "config:check 未通过: "+strings.Join(problems, "; "))
			}
			schemaN := 0
			for _, sc := range o.ConfigSchemas {
				if sc.Validate != nil {
					schemaN++
				}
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
	})

	migrateCmd := &cobra.Command{
		Use:               "migrate",
		Short:             "执行未应用的迁移",
		PersistentPreRunE: requireDB,
		RunE: func(cmd *cobra.Command, args []string) error {
			return migrate.NewRunner(o.DB, logger).Migrate(cmd.Context(), o.Migrations)
		},
	}
	root.AddCommand(migrateCmd)

	var step int
	rollbackCmd := &cobra.Command{
		Use:               "migrate:rollback",
		Short:             "回滚最近批次的迁移",
		PersistentPreRunE: requireDB,
		RunE: func(cmd *cobra.Command, args []string) error {
			return migrate.NewRunner(o.DB, logger).Rollback(cmd.Context(), o.Migrations, step)
		},
	}
	rollbackCmd.Flags().IntVar(&step, "step", 1, "回滚批次数")
	root.AddCommand(rollbackCmd)

	root.AddCommand(&cobra.Command{
		Use:               "migrate:status",
		Short:             "查看迁移状态",
		PersistentPreRunE: requireDB,
		RunE: func(cmd *cobra.Command, args []string) error {
			rows, err := migrate.NewRunner(o.DB, logger).Status(cmd.Context(), o.Migrations)
			if err != nil {
				return err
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
	})

	var force bool
	freshCmd := &cobra.Command{
		Use:               "migrate:fresh",
		Short:             "回滚全部迁移并重新执行（生产 MUST 拒绝除非 --force）",
		PersistentPreRunE: requireDB,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !force {
				fmt.Println("migrate:fresh 为破坏性操作；生产环境必须显式 --force（文档 04 §8）")
				return errs.NewError("conflict", "migrate:fresh 需要 --force")
			}
			return migrate.NewRunner(o.DB, logger).Fresh(cmd.Context(), o.Migrations)
		},
	}
	freshCmd.Flags().BoolVar(&force, "force", false, "确认执行破坏性回滚")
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

	queueFailedCmd := &cobra.Command{
		Use:   "queue:failed",
		Short: "列出归档的失败任务",
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.Worker == nil {
				return errs.NewError("internal_error", "queue:failed 需要 cli.Options.Worker")
			}
			limit, _ := cmd.Flags().GetInt("limit")
			items, err := o.Worker.Failed(cmd.Context(), limit)
			if err != nil {
				return err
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
	root.AddCommand(queueFailedCmd)

	root.AddCommand(&cobra.Command{
		Use:   "queue:retry <id> [id...]",
		Short: "重投失败任务（原子恢复元数据）",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.Worker == nil {
				return errs.NewError("internal_error", "queue:retry 需要 cli.Options.Worker")
			}
			n, err := o.Worker.RetryFailed(cmd.Context(), args)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "requeued %d\n", n)
			return err
		},
	})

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
