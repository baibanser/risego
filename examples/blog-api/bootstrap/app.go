// Package bootstrap 应用唯一装配点（文档 02 §6）：显式装配，无全局容器（D03）。
// 全部子命令（serve/migrate/db:seed/queue:work/route:list/...）共用本装配。
package bootstrap

import (
	"context"
	"encoding/json"
	"html/template"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/auth/rbac"
	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/cli"
	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/controller"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/job"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/service"
	webcontroller "github.com/baibanser/risego/v2/examples/blog-api/app/web/controller"
	"github.com/baibanser/risego/v2/examples/blog-api/database/migrations"
	"github.com/baibanser/risego/v2/examples/blog-api/database/seeders"
	"github.com/baibanser/risego/v2/examples/blog-api/routes"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/paginate"
	"github.com/baibanser/risego/v2/queue"
	"github.com/baibanser/risego/v2/view"
)

// DatabaseConfig 数据库配置（config/database.yaml）：
// dsn 必填；其余字段空/零值使用 database.Options 默认值（20/2/30m/0/100ms）。
// 环境变量覆盖：RISEGO_DATABASE_<FIELD大写>（如 RISEGO_DATABASE_DSN）。
type DatabaseConfig struct {
	DSN                 string        `yaml:"dsn" config:"required"`
	MaxConns            int           `yaml:"max_conns"`
	MinConns            int           `yaml:"min_conns"`
	ConnMaxLifetime     time.Duration `yaml:"conn_max_lifetime"`
	ConnectRetries      int           `yaml:"connect_retries"`
	ConnectRetryBackoff time.Duration `yaml:"connect_retry_backoff"`
}

// AuthConfig JWT 认证配置（config/auth.yaml）：secret 必填且 ≥32 字节，audience 默认 blog-api。
type AuthConfig struct {
	Secret   string `yaml:"secret" config:"required"`
	Audience string `yaml:"audience"`
}

// AppConfig 应用配置（config/app.yaml）：addr 为空时默认 ":8080"。
type AppConfig struct {
	Addr string `yaml:"addr"`
}

// ViewConfig 模板目录（config/view.yaml）；空 → 自动探测 view。
type ViewConfig struct {
	Directory string `yaml:"directory"`
}

// Execute 装配并进入 CLI 分发（cli.Execute 不返回直至命令结束）。
func Execute() error {
	ctx := context.Background()

	cfgDir := resolveConfigDir()
	dbCfg, err := config.Load[DatabaseConfig]("database", config.WithDir(cfgDir))
	if err != nil {
		return err
	}
	authCfg, err := config.Load[AuthConfig]("auth", config.WithDir(cfgDir))
	if err != nil {
		return err
	}
	appCfg, err := config.Load[AppConfig]("app", config.WithDir(cfgDir))
	if err != nil {
		return err
	}
	viewCfg, err := config.Load[ViewConfig]("view", config.WithDir(cfgDir))
	if err != nil {
		return err
	}

	maxConns, err := clampConnCount(dbCfg.MaxConns, "max_conns")
	if err != nil {
		return err
	}
	minConns, err := clampConnCount(dbCfg.MinConns, "min_conns")
	if err != nil {
		return err
	}
	pool, err := database.Open(ctx, database.Options{
		DSN:                 dbCfg.DSN,
		MaxConns:            maxConns,
		MinConns:            minConns,
		ConnMaxLifetime:     dbCfg.ConnMaxLifetime,
		ConnectRetries:      dbCfg.ConnectRetries,
		ConnectRetryBackoff: dbCfg.ConnectRetryBackoff,
	})
	if err != nil {
		return err
	}
	db := database.New(pool)
	defer db.Close()

	// ORM 仓储：业务依赖经构造函数注入，不经全局容器
	// Post 仓储声明 Author/Comments 关系，仅在查询显式 Preload 时加载（ADR-046）。
	userRepo := orm.New[model.User](db)
	commentRepo := orm.New[model.Comment](db)
	postRepo := orm.New[model.Post](db,
		orm.WithBelongsTo[model.Post, model.User]("Author", "UserID", "id", userRepo),
		orm.WithHasMany[model.Post, model.Comment]("Comments", "ID", "post_id", commentRepo),
	)
	cacheStore := memory.New() // 演示用内存缓存（单实例；生产替换为 cache/redis）
	// 用户详情缓存与种子/路由共用同一 Service 与缓存实例（写路径失效才有效）。
	userSvc := service.NewUserService(db, userRepo, cacheStore)

	// RBAC（ADR-013）：建表 + 幂等种子 + Store
	if err := rbac.EnsureTables(ctx, db); err != nil {
		return err
	}
	rbacStore := rbac.NewStore(db)
	seed := func(ctx context.Context) error {
		if err := rbac.SeedDefaults(ctx, db, map[string][]string{
			"admin":  {"*"},
			"editor": {"post.create", "post.update"},
		}); err != nil {
			return err
		}
		adminID, err := seedDemoUsers(ctx, rbacStore, userSvc)
		if err != nil {
			return err
		}
		created, err := seeders.DemoContent(ctx, postRepo, commentRepo, adminID)
		if err != nil {
			return err
		}
		if created > 0 {
			slog.Info("seeded demo posts", "count", created)
		}
		return nil
	}
	// 种子经 db:seed 子命令执行：迁移前 user/post 表可能尚不存在，
	// 装配期无条件运行会导致全新数据库上 `migrate` 失败。
	postSvc := service.NewPostService(db, postRepo, commentRepo, cacheStore)

	// JWT issuer（S07）：密钥经 env 注入，不落盘；audience 默认 blog-api。
	issuer, err := auth.NewHS256([]byte(authCfg.Secret), defaultString(authCfg.Audience, "blog-api"))
	if err != nil {
		return err
	}

	// 队列：PG 后端（D13）+ HandlerRegistry 显式注册（payload → Job 重建）
	if err := queue.EnsureTables(ctx, db); err != nil {
		return err
	}
	worker := queue.NewWorker(queue.NewPostgresBackend(db), queue.HandlerRegistry{
		"post.summarize": func(payload []byte) (queue.Job, error) {
			j := job.NewSummarizePostJob(postRepo, 0)
			if err := json.Unmarshal(payload, j); err != nil {
				return nil, err
			}
			return j, nil
		},
	})

	app := risego.New(
		risego.WithDB(db), // 框架内部使用；业务依赖经构造函数注入
		risego.WithAddr(defaultString(appCfg.Addr, ":8080")),
		risego.WithViewConfig(view.Config{
			Directory: resolveViewDir(viewCfg.Directory),
			Globals:   map[string]any{"site_name": "RiseGo 博客"},
		}),
		// V2.0/ADR-076：分页 HTML 由应用层显式注册受控函数（paginate.Links），
		// 默认 ±2 页码窗口 + 首尾页/省略号折叠（ADR-093），view 包本身不依赖 paginate。
		risego.WithViewFuncs(template.FuncMap{
			"pagination": func(p paginate.PageInfo) template.HTML { return paginate.Links(p) },
		}),
	)
	app.Use(
		middleware.Recover(),
		middleware.RequestID(),
		middleware.AccessLog(slog.Default()),
		middleware.SecurityHeaders(),
	)
	app.Routes(func(r *risego.Router) {
		// API：JWT + RBAC（仅 /api/v1 分组）
		routes.Register(r, rbac.Middleware(issuer, rbacStore),
			controller.NewUserController(userSvc),
			controller.NewPostController(postSvc),
		)
		// Web MVC 页面：无需 Token，复合同一个 PostService；静态样式经 /assets 提供
		routes.RegisterWeb(r, resolveAssetsDir(), webcontroller.NewPostController(postSvc))
	})

	// D14：内置子命令（serve/migrate/migrate:status/db:seed/queue:work/route:list/...）
	return cli.Execute(cli.Options{
		App:        app,
		DB:         db,
		Migrations: migrations.All(),
		Worker:     worker,
		Seeder:     seed,
	})
}

// seedDemoUsers 演示用户：admin/admin@blog.local、editor/editor@blog.local，
// 关联角色后签发 JWT（sub=<用户 ID>）即可演示 RBAC（无需手工 psql）。
// 返回 admin 用户 ID，供示例文章作为作者。
func seedDemoUsers(ctx context.Context, store *rbac.Store, users *service.UserService) (int64, error) {
	demo := []struct{ username, email, role string }{
		{"admin", "admin@blog.local", "admin"},
		{"editor", "editor@blog.local", "editor"},
	}
	var adminID int64
	for _, d := range demo {
		u, err := users.FirstOrCreateByUsername(ctx, d.username, d.email)
		if err != nil {
			return 0, err
		}
		if err := store.AssignRole(ctx, u.ID, d.role); err != nil {
			return 0, err
		}
		if d.username == "admin" {
			adminID = u.ID
		}
	}
	return adminID, nil
}

// resolveConfigDir 定位示例配置目录：兼容仓库根（go run ./examples/blog-api）、
// 示例目录（cd examples/blog-api && go run .）与包测试目录；BLOG_CONFIG_DIR 可显式覆盖。
func resolveConfigDir() string {
	if d := os.Getenv("BLOG_CONFIG_DIR"); d != "" {
		return d
	}
	for _, d := range []string{"examples/blog-api/config", "config", "../config"} {
		if fi, err := os.Stat(filepath.Join(d, "database.yaml")); err == nil && !fi.IsDir() {
			return d
		}
	}
	return "config"
}

// resolveAssetsDir 定位静态资源目录（/assets → public/assets）；
// 兼容仓库根、示例目录与包测试目录运行，BLOG_ASSETS_DIR 可显式覆盖。
func resolveAssetsDir() string {
	if d := os.Getenv("BLOG_ASSETS_DIR"); d != "" {
		return d
	}
	for _, d := range []string{"public/assets", "examples/blog-api/public/assets", "../public/assets"} {
		if fi, err := os.Stat(filepath.Join(d, "style.css")); err == nil && !fi.IsDir() {
			return d
		}
	}
	return "public/assets"
}

// resolveViewDir 兼容从仓库根（go run ./examples/blog-api）、示例目录与包测试目录运行。
// 优先级：config/view.yaml（或 RISEGO_VIEW_DIRECTORY）→ BLOG_VIEW_DIR → 自动探测。
func resolveViewDir(configured string) string {
	candidates := make([]string, 0, 5)
	if configured != "" {
		candidates = append(candidates, configured)
	}
	if d := os.Getenv("BLOG_VIEW_DIR"); d != "" {
		candidates = append(candidates, d)
	}
	candidates = append(candidates,
		"view",
		"examples/blog-api/view",
		"../view",
	)
	for _, d := range candidates {
		// 以示例布局文件为标记，避免从仓库根运行时误命中框架的 view/ 源码包目录。
		if _, err := os.Stat(filepath.Join(d, "layout", "base.html")); err == nil { //nolint:gosec // 候选目录来自固定列表或启动期环境变量（示例布局探测），不接收请求输入
			return d
		}
	}
	if configured != "" {
		return configured
	}
	return "view"
}

// clampConnCount 校验连接数配置在 int32 安全范围（database.Options 使用 int32）。
func clampConnCount(v int, field string) (int32, error) {
	if v < -(1<<30) || v > 1<<30 {
		return 0, errs.NewError("invalid_argument", "blog-api: database."+field+" 超出连接数范围")
	}
	return int32(v), nil //nolint:gosec // 已显式限定在 int32 安全范围内
}

func defaultString(v, def string) string {
	if v != "" {
		return v
	}
	return def
}
