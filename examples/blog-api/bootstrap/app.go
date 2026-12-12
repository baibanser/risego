// Package bootstrap 应用唯一装配点（文档 02 §6）：显式装配，无全局容器（D03）。
// 全部子命令（serve/migrate/db:seed/queue:work/route:list/...）共用本装配。
package bootstrap

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/auth"
	"github.com/baibanser/risego/auth/rbac"
	"github.com/baibanser/risego/cli"
	"github.com/baibanser/risego/config"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/examples/blog-api/app/api/controller"
	"github.com/baibanser/risego/examples/blog-api/app/api/job"
	"github.com/baibanser/risego/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/examples/blog-api/database/migrations"
	"github.com/baibanser/risego/examples/blog-api/routes"
	"github.com/baibanser/risego/middleware"
	"github.com/baibanser/risego/orm"
	"github.com/baibanser/risego/queue"
)

// 配置结构（ADR-007）：yaml（config/*.yaml）→ env RISEGO_<NAME>_<FIELD> 覆盖 → required 校验。
// yaml 缺失视为空配置，纯 env 亦可运行。
type DatabaseConfig struct {
	DSN string `config:"required"`
}

type AuthConfig struct {
	Secret string `config:"required"` // JWT 密钥，≥32 字节（S07）
}

type AppConfig struct {
	Addr string // 空 → 默认 :8080
}

// Execute 装配并进入 CLI 分发（cli.Execute 不返回直至命令结束）。
func Execute() error {
	ctx := context.Background()

	dbCfg, err := config.Load[DatabaseConfig]("database")
	if err != nil {
		return err
	}
	authCfg, err := config.Load[AuthConfig]("auth")
	if err != nil {
		return err
	}
	appCfg, err := config.Load[AppConfig]("app")
	if err != nil {
		return err
	}

	pool, err := database.Open(ctx, database.Options{DSN: dbCfg.DSN})
	if err != nil {
		return err
	}
	db := database.New(pool)
	defer db.Close()

	// ORM 仓储：业务依赖经构造函数注入，不经全局容器
	userRepo := orm.New[model.User](db)
	postRepo := orm.New[model.Post](db)

	// RBAC（ADR-013）：建表 + 幂等种子 + Store
	if err := rbac.EnsureTables(ctx, db); err != nil {
		return err
	}
	seed := func(ctx context.Context) error {
		if err := rbac.SeedDefaults(ctx, db, map[string][]string{
			"admin":  {"*"},
			"editor": {"post.create", "post.update"},
		}); err != nil {
			return err
		}
		return seedDemoUsers(ctx, rbac.NewStore(db), service.NewUserService(userRepo))
	}
	if err := seed(ctx); err != nil { // 启动期幂等种子（db:seed 可重复触发）
		return err
	}

	// JWT issuer（S07）：密钥经 env 注入，不落盘
	issuer, err := auth.NewHS256([]byte(authCfg.Secret), "blog-api")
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
	)
	app.Use(
		middleware.Recover(),
		middleware.RequestID(),
		middleware.AccessLog(slog.Default()),
		middleware.SecurityHeaders(),
	)
	// rbac.Middleware 替代 TokenAuth：Token → 自动查表装配 Permissions（ADR-013）
	app.Use(rbac.Middleware(issuer, rbac.NewStore(db)))
	app.Routes(func(r *risego.Router) {
		routes.Register(r,
			controller.NewUserController(service.NewUserService(userRepo)),
			controller.NewPostController(service.NewPostService(db, postRepo)),
		)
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
func seedDemoUsers(ctx context.Context, store *rbac.Store, users *service.UserService) error {
	demo := []struct{ username, email, role string }{
		{"admin", "admin@blog.local", "admin"},
		{"editor", "editor@blog.local", "editor"},
	}
	for _, d := range demo {
		u, err := users.FirstOrCreateByUsername(ctx, d.username, d.email)
		if err != nil {
			return err
		}
		if err := store.AssignRole(ctx, u.ID, d.role); err != nil {
			return err
		}
	}
	return nil
}

func defaultString(v, def string) string {
	if v != "" {
		return v
	}
	return def
}
