// Package bootstrap 是示例应用的唯一显式装配点：
// 加载模块级配置、构造各模块 Service/Controller、注册路由并显式传入认证包装。
package bootstrap

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/multi-module/app/catalog/controller"
	catalogroutes "github.com/baibanser/risego/v2/examples/multi-module/app/catalog/routes"
	catalogservice "github.com/baibanser/risego/v2/examples/multi-module/app/catalog/service"
	orderscontroller "github.com/baibanser/risego/v2/examples/multi-module/app/orders/controller"
	ordersroutes "github.com/baibanser/risego/v2/examples/multi-module/app/orders/routes"
	ordersservice "github.com/baibanser/risego/v2/examples/multi-module/app/orders/service"
	"github.com/baibanser/risego/v2/examples/multi-module/routes"
	"github.com/baibanser/risego/v2/middleware"
)

// CatalogConfig catalog 模块独立配置（config/catalog.yaml；env RISEGO_CATALOG_* 覆盖）。
type CatalogConfig struct {
	Currency     string        `yaml:"currency"`
	RefreshAfter time.Duration `yaml:"refresh_after"`
}

// OrdersConfig orders 模块独立配置（config/orders.yaml；env RISEGO_ORDERS_* 覆盖）。
type OrdersConfig struct {
	DefaultQuantity int  `yaml:"default_quantity"`
	AllowBackorder  bool `yaml:"allow_backorder"`
}

// DatabaseConfig 可选 PostgreSQL 配置（config/database.yaml；DSN 为空时使用内存仓储）。
type DatabaseConfig struct {
	DSN      string `yaml:"dsn"`
	MaxConns int    `yaml:"max_conns"`
	MinConns int    `yaml:"min_conns"`
}

// Run 构造应用并阻塞运行 HTTP 服务（main 入口使用）。
func Run() error {
	app, err := New()
	if err != nil {
		return err
	}
	return app.Run()
}

// New 加载模块配置并构造应用；database.yaml/env 配置了 DSN 时启用 PostgreSQL + ORM 仓储，
// 否则使用内存仓储（不依赖数据库）。由 New 打开的数据库在 App 停机时经 StageClose 关闭。
func New(opts ...risego.Option) (*risego.App, error) {
	dir := resolveConfigDir()
	catalogCfg, err := config.Load[CatalogConfig]("catalog", config.WithDir(dir))
	if err != nil {
		return nil, err
	}
	ordersCfg, err := config.Load[OrdersConfig]("orders", config.WithDir(dir))
	if err != nil {
		return nil, err
	}
	dbCfg, err := config.Load[DatabaseConfig]("database", config.WithDir(dir))
	if err != nil {
		return nil, err
	}
	slog.Info("multi-module config loaded",
		"currency", catalogCfg.Currency,
		"refresh_after", catalogCfg.RefreshAfter,
		"default_quantity", ordersCfg.DefaultQuantity,
		"allow_backorder", ordersCfg.AllowBackorder,
	)

	var db *database.DB
	if dbCfg.DSN != "" {
		maxConns, err := clampConnCount(dbCfg.MaxConns, "max_conns")
		if err != nil {
			return nil, err
		}
		minConns, err := clampConnCount(dbCfg.MinConns, "min_conns")
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		pool, err := database.Open(ctx, database.Options{
			DSN:      dbCfg.DSN,
			MaxConns: maxConns,
			MinConns: minConns,
		})
		if err != nil {
			return nil, err
		}
		db = database.New(pool)
	}
	app := buildAppWithDB(db, nil, opts...)
	if db != nil {
		app.OnShutdown(risego.StageClose, "database", func(ctx context.Context) error {
			db.Close()
			return nil
		})
	}
	return app, nil
}

// NewWithDB 构造使用 PostgreSQL + ORM 仓储的示例应用；db 生命周期由调用方负责。
func NewWithDB(db *database.DB, opts ...risego.Option) *risego.App {
	return buildAppWithDB(db, nil, opts...)
}

// buildApp 允许 bootstrap 测试注入测试中间件（不对外导出）。
func buildApp(extra []risego.Middleware, opts ...risego.Option) *risego.App {
	return buildAppWithDB(nil, extra, opts...)
}

func buildAppWithDB(db *database.DB, extra []risego.Middleware, opts ...risego.Option) *risego.App {
	app := risego.New(opts...)
	app.UseInfrastructure(
		middleware.RequestID(),
		middleware.AccessLog(slog.Default()),
		middleware.Recover(),
		middleware.SecurityHeaders(),
		middleware.BodyLimit(1<<20),
	)
	if len(extra) > 0 {
		app.Use(extra...)
	}

	var catalogSvc *catalogservice.ProductService
	var orderSvc *ordersservice.OrderService
	if db != nil {
		catalogSvc = catalogservice.NewProductServiceWithDB(db)
		orderSvc = ordersservice.NewOrderServiceWithDB(db, catalogSvc) // 跨模块协作：接口注入 catalog 实现
	} else {
		catalogSvc = catalogservice.NewProductService()
		orderSvc = ordersservice.NewOrderService(catalogSvc)
	}
	catalogCtrl := controller.NewProductController(catalogSvc)
	orderCtrl := orderscontroller.NewOrderController(orderSvc)

	app.Routes(func(r *risego.Router) {
		r.Get("/healthz", func(c *risego.Context) error {
			return c.Success("ok", map[string]any{"status": "up"})
		})
		r.Group("/api/v1", func(g *risego.Group) {
			catalogroutes.RegisterProductRoutes(g, catalogCtrl, routes.RequireAuth)
			ordersroutes.RegisterOrderRoutes(g, orderCtrl, routes.RequireAuth)
		})
	})
	return app
}

// resolveConfigDir 定位示例配置目录：兼容仓库根运行、示例目录与包测试目录；MULTI_MODULE_CONFIG_DIR 可覆盖。
func resolveConfigDir() string {
	if d := os.Getenv("MULTI_MODULE_CONFIG_DIR"); d != "" {
		return d
	}
	for _, d := range []string{"examples/multi-module/config", "config", "../config"} {
		if fi, err := os.Stat(filepath.Join(d, "catalog.yaml")); err == nil && !fi.IsDir() {
			return d
		}
	}
	return "config"
}

// clampConnCount 校验连接数配置在 int32 安全范围（database.Options 使用 int32）。
func clampConnCount(v int, field string) (int32, error) {
	if v < -(1<<30) || v > 1<<30 {
		return 0, errs.NewError("invalid_argument", "multi-module: database."+field+" 超出连接数范围")
	}
	return int32(v), nil //nolint:gosec // 已显式限定在 int32 安全范围内
}
