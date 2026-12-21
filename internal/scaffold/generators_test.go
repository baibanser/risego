package scaffold_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/scaffold"
)

// RG20-038：make:resource --auth=none / --timestamps=tp51 与默认选项。
func TestMakeResourceAuthNoneAndTP51Timestamps(t *testing.T) {
	root := gen(t, "")
	err := scaffold.MakeCRUDWithOptions(root, "example.com/app", "api", "Order",
		scaffold.CRUDOptions{AuthNone: true, UUIDPK: true, Timestamps: "tp51"},
		"title:string:64,code:string:32:unique")
	if err != nil {
		t.Fatalf("MakeCRUDWithOptions: %v", err)
	}
	routePath := filepath.Join(root, "app", "api", "routes", "order.go")
	route := readFile(t, routePath)
	if !strings.HasPrefix(route, "//rise:auth=none\n") {
		t.Fatalf("--auth=none 路由文件头应带 //rise:auth=none 标记:\n%s", route)
	}
	if strings.Contains(route, "auth func(risego.Handler) risego.Handler") ||
		strings.Contains(route, "auth(ctrl.") || strings.Contains(route, "if auth == nil") {
		t.Fatalf("--auth=none 路由不得接收或使用认证包装:\n%s", route)
	}
	for _, want := range []string{
		"func RegisterOrderRoutes(g *risego.Group, ctrl *controller.OrderController)",
		`g.Get("/order", ctrl.Index)`, `g.Post("/order", ctrl.Create)`,
		`g.Patch("/order/{id}", ctrl.Patch)`, `g.Delete("/order/{id}", ctrl.Destroy)`,
	} {
		if !strings.Contains(route, want) {
			t.Fatalf("--auth=none 路由缺少 %q:\n%s", want, route)
		}
	}
	parseGoFile(t, routePath)
	rtestPath := filepath.Join(root, "app", "api", "routes", "order_test.go")
	rtest := readFile(t, rtestPath)
	if !strings.Contains(rtest, "TestRegisterOrderRoutesAuthNone") || strings.Contains(rtest, "AuthRequired") {
		t.Fatalf("--auth=none 路由测试模板不符:\n%s", rtest)
	}
	parseGoFile(t, rtestPath)

	modPath := filepath.Join(root, "app", "api", "module.go")
	mod := readFile(t, modPath)
	parseGoFile(t, modPath)
	call := "moduleRoutes.RegisterOrderRoutes(g, moduleController.NewOrderController(moduleService.NewOrderService(db)))"
	if !strings.Contains(mod, call) {
		t.Fatalf("模块入口应以无 auth 参数调用 --auth=none 资源:\n%s", mod)
	}
	if strings.Contains(mod, call+", auth") {
		t.Fatalf("--auth=none 模块注册不应追加 auth 参数:\n%s", mod)
	}

	mig := readFile(t, filepath.Join(root, "database", "migrations", "0001_create_order.go"))
	for _, want := range []string{
		"schema.TP51TimestampsTZ(t)", "create_time", "delete_time",
		`t.UniqueIndex("code").Where("delete_time IS NULL")`,
	} {
		if !strings.Contains(mig, want) {
			t.Fatalf("tp51 迁移缺少 %q:\n%s", want, mig)
		}
	}
	if strings.Contains(mig, "TimestampsTZ()") || strings.Contains(mig, "SoftDeletesTZ()") || strings.Contains(mig, "deleted_at") {
		t.Fatalf("tp51 迁移不应生成默认 laravel 列名:\n%s", mig)
	}
	svc := readFile(t, filepath.Join(root, "app", "api", "service", "order.go"))
	for _, want := range []string{
		`orm.WithUUIDPK[model.Order]()`,
		`orm.WithTP51Timestamps[model.Order]()`,
	} {
		if !strings.Contains(svc, want) {
			t.Fatalf("tp51 Service 仓储选项缺少 %q:\n%s", want, svc)
		}
	}

	// 第二个资源：默认 required + laravel，验证无 UUID/无 tp51 分支与默认认证包装。
	if err := scaffold.MakeCRUDWithOptions(root, "example.com/app", "api", "Invoice", scaffold.CRUDOptions{},
		"title:string:64,code:string:32:unique"); err != nil {
		t.Fatalf("默认 MakeCRUDWithOptions: %v", err)
	}
	inRoute := readFile(t, filepath.Join(root, "app", "api", "routes", "invoice.go"))
	if strings.Contains(inRoute, "//rise:auth=none") ||
		!strings.Contains(inRoute, "auth func(risego.Handler) risego.Handler") ||
		!strings.Contains(inRoute, `g.Get("/invoice", auth(ctrl.Index))`) {
		t.Fatalf("默认路由应保持 required 认证包装:\n%s", inRoute)
	}
	inMod := readFile(t, modPath)
	if !strings.Contains(inMod, "moduleRoutes.RegisterInvoiceRoutes(g, moduleController.NewInvoiceController(moduleService.NewInvoiceService(db)), auth)") {
		t.Fatalf("默认资源模块注册应传 auth:\n%s", inMod)
	}
	inMig := readFile(t, filepath.Join(root, "database", "migrations", "0002_create_invoice.go"))
	for _, want := range []string{"t.TimestampsTZ()", "t.SoftDeletesTZ()", `t.UniqueIndex("code").Where("deleted_at IS NULL")`} {
		if !strings.Contains(inMig, want) {
			t.Fatalf("默认迁移缺少 %q:\n%s", want, inMig)
		}
	}
	inSvc := readFile(t, filepath.Join(root, "app", "api", "service", "invoice.go"))
	if !strings.Contains(inSvc, "return orm.New[model.Invoice](exec)") || strings.Contains(inSvc, "WithTimestampColumns") {
		t.Fatalf("默认 Service 不应生成时间戳覆盖选项:\n%s", inSvc)
	}
}

// RG20-038：非法 --timestamps 在写入前拒绝。
func TestMakeResourceInvalidTimestampsNoFiles(t *testing.T) {
	root := gen(t, "")
	err := scaffold.MakeCRUDWithOptions(root, "example.com/app", "api", "Order", scaffold.CRUDOptions{Timestamps: "sqlite"})
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 timestamps 应 invalid_argument: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "routes", "order.go")); !os.IsNotExist(err) {
		t.Fatalf("非法 timestamps 不应生成路由文件: %v", err)
	}
}

// RG20-038：make:command 生成命令文件并维护 commands.All() 注册表。
func TestMakeCommandGenerator(t *testing.T) {
	root := gen(t, "")
	regRel := filepath.Join(root, "app", "command", "commands.go")
	reg := readFile(t, regRel)
	if !strings.Contains(reg, "func All() []*cobra.Command") || !strings.Contains(reg, "// <rise:commands>") {
		t.Fatalf("Starter 应生成 commands.All() 注册表:\n%s", reg)
	}
	boot0 := readFile(t, filepath.Join(root, "bootstrap", "app.go"))
	if !strings.Contains(boot0, "commands.All()") || !strings.Contains(boot0, `commands "example.com/app/app/command"`) {
		t.Fatalf("Starter bootstrap 应接入 commands.All():\n%s", boot0)
	}

	if err := scaffold.MakeCommand(root, "ping"); err != nil {
		t.Fatalf("MakeCommand ping: %v", err)
	}
	cmdPath := filepath.Join(root, "app", "command", "ping.go")
	cmd := readFile(t, cmdPath)
	parseGoFile(t, cmdPath)
	for _, want := range []string{"package command", "func NewPingCommand() *cobra.Command", `Use:   "ping"`, `"ping ok"`} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("生成命令缺少 %q:\n%s", want, cmd)
		}
	}
	if !strings.Contains(readFile(t, regRel), "NewPingCommand(),") {
		t.Fatalf("commands.go 未登记 NewPingCommand:\n%s", readFile(t, regRel))
	}
	parseGoFile(t, regRel)

	// 第二个命令（含冒号分段）追加登记且不重复 import/登记。
	if err := scaffold.MakeCommand(root, "app:sync"); err != nil {
		t.Fatalf("MakeCommand app:sync: %v", err)
	}
	syncPath := filepath.Join(root, "app", "command", "app_sync.go")
	syncRaw := readFile(t, syncPath)
	parseGoFile(t, syncPath)
	for _, want := range []string{"func NewAppSyncCommand() *cobra.Command", `Use:   "app:sync"`} {
		if !strings.Contains(syncRaw, want) {
			t.Fatalf("app:sync 命令缺少 %q:\n%s", want, syncRaw)
		}
	}
	reg = readFile(t, regRel)
	if strings.Count(reg, "NewPingCommand(),") != 1 || strings.Count(reg, "NewAppSyncCommand(),") != 1 {
		t.Fatalf("commands.go 登记应各出现一次:\n%s", reg)
	}
	if got := readFile(t, filepath.Join(root, "bootstrap", "app.go")); got != boot0 {
		t.Fatal("make:command 不应修改 bootstrap/app.go")
	}

	// 冲突回滚：重复命令不改写注册表、不覆盖文件。
	regBefore := readFile(t, regRel)
	if err := scaffold.MakeCommand(root, "ping"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复 make:command 应 conflict: %v", err)
	}
	if got := readFile(t, regRel); got != regBefore {
		t.Fatal("冲突失败后 commands.go 不应改变")
	}

	// 标记区损坏：报错、不改注册表且不留下新命令文件。
	broken := strings.Replace(reg, "// </rise:commands>", "", 1)
	if err := os.WriteFile(regRel, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffold.MakeCommand(root, "audit"); err == nil {
		t.Fatal("commands.go 标记损坏应报错")
	}
	if got := readFile(t, regRel); got != broken {
		t.Fatal("标记损坏失败后 commands.go 不应被改写")
	}
	if _, err := os.Stat(filepath.Join(root, "app", "command", "audit.go")); !os.IsNotExist(err) {
		t.Fatalf("标记损坏失败不应留下 audit 命令文件: %v", err)
	}

	// 非法命令名在写入前拒绝。
	root2 := gen(t, "")
	reg2Path := filepath.Join(root2, "app", "command", "commands.go")
	reg2 := readFile(t, reg2Path)
	for _, bad := range []string{"", "../evil", "Bad Name", "1bad", "app:", ":x"} {
		if err := scaffold.MakeCommand(root2, bad); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法命令名 %q 应 invalid_argument，实际 %v", bad, err)
		}
	}
	if got := readFile(t, reg2Path); got != reg2 {
		t.Fatal("非法命令名不应修改 commands.go")
	}
	if entries, _ := os.ReadDir(filepath.Join(root2, "app", "command")); len(entries) != 1 {
		t.Fatalf("非法命令名不应新增文件: %v", entries)
	}

	// 用户手写无标记 commands.go：不覆盖，仅生成命令文件。
	root3 := gen(t, "")
	userReg := filepath.Join(root3, "app", "command", "commands.go")
	if err := os.WriteFile(userReg, []byte("package command\n\n// user registry\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffold.MakeCommand(root3, "audit"); err != nil {
		t.Fatalf("用户手写 commands.go 时仍应生成命令文件: %v", err)
	}
	if got := readFile(t, userReg); got != "package command\n\n// user registry\n" {
		t.Fatalf("用户手写 commands.go 不得被覆盖: %q", got)
	}
	if _, err := os.Stat(filepath.Join(root3, "app", "command", "audit.go")); err != nil {
		t.Fatalf("audit 命令文件未生成: %v", err)
	}
}

// RG20-038：make:middleware 生成标准 Handler 中间件，不修改 bootstrap。
func TestMakeMiddlewareGenerator(t *testing.T) {
	root := gen(t, "")
	boot0 := readFile(t, filepath.Join(root, "bootstrap", "app.go"))
	if err := scaffold.MakeMiddleware(root, "Audit"); err != nil {
		t.Fatalf("MakeMiddleware Audit: %v", err)
	}
	auditPath := filepath.Join(root, "app", "http", "middleware", "audit.go")
	audit := readFile(t, auditPath)
	parseGoFile(t, auditPath)
	for _, want := range []string{"package middleware", "func Audit(next risego.Handler) risego.Handler", `"github.com/baibanser/risego/v2"`} {
		if !strings.Contains(audit, want) {
			t.Fatalf("Audit 中间件缺少 %q:\n%s", want, audit)
		}
	}
	if err := scaffold.MakeMiddleware(root, "request_log"); err != nil {
		t.Fatalf("MakeMiddleware request_log: %v", err)
	}
	reqPath := filepath.Join(root, "app", "http", "middleware", "request_log.go")
	req := readFile(t, reqPath)
	parseGoFile(t, reqPath)
	if !strings.Contains(req, "func RequestLog(next risego.Handler) risego.Handler") {
		t.Fatalf("request_log 中间件函数名不符:\n%s", req)
	}
	if got := readFile(t, filepath.Join(root, "bootstrap", "app.go")); got != boot0 {
		t.Fatal("make:middleware 不应修改 bootstrap/app.go")
	}
	if err := scaffold.MakeMiddleware(root, "Audit"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复 make:middleware 应 conflict: %v", err)
	}
	for _, bad := range []string{"", "../evil", "1abc", "bad name", "a/b"} {
		if err := scaffold.MakeMiddleware(root, bad); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法中间件名 %q 应 invalid_argument，实际 %v", bad, err)
		}
	}
}

func TestMakeCRUDBelongsToTargetTP51Propagation(t *testing.T) {
	cases := []struct {
		name          string
		targetOpts    scaffold.CRUDOptions
		orderOpts     scaffold.CRUDOptions
		wantTargetOpt bool
	}{
		{"both tp51", scaffold.CRUDOptions{Timestamps: "tp51"}, scaffold.CRUDOptions{Timestamps: "tp51"}, true},
		{"target laravel order tp51", scaffold.CRUDOptions{}, scaffold.CRUDOptions{Timestamps: "tp51"}, false},
		{"target tp51 order laravel", scaffold.CRUDOptions{Timestamps: "tp51"}, scaffold.CRUDOptions{}, true},
		{"both laravel", scaffold.CRUDOptions{}, scaffold.CRUDOptions{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := gen(t, "")
			if err := scaffold.MakeCRUDWithOptions(root, "example.com/app", "api", "User", tc.targetOpts,
				"name:string:64"); err != nil {
				t.Fatalf("MakeCRUD User: %v", err)
			}
			if err := scaffold.MakeCRUDWithOptions(root, "example.com/app", "api", "Order", tc.orderOpts,
				"title:string:64,user_id:bigint:ref=user.id:belongs=User"); err != nil {
				t.Fatalf("MakeCRUD Order: %v", err)
			}
			svc := readFile(t, filepath.Join(root, "app", "api", "service", "order.go"))
			whileTarget := `orm.WithBelongsTo[model.Order, model.User]("User", "UserID", "id", orm.New[model.User](exec, orm.WithTP51Timestamps[model.User]())),`
			plainTarget := `orm.WithBelongsTo[model.Order, model.User]("User", "UserID", "id", orm.New[model.User](exec)),`
			if tc.wantTargetOpt {
				if !strings.Contains(svc, whileTarget) {
					t.Fatalf("Order service should propagate target tp51 option:\n%s", svc)
				}
			} else if !strings.Contains(svc, plainTarget) {
				t.Fatalf("Order service should keep plain target repo:\n%s", svc)
			}
			orderOpt := `orm.WithTP51Timestamps[model.Order]()`
			if has := strings.Contains(svc, orderOpt); has != (tc.orderOpts.Timestamps == "tp51") {
				t.Fatalf("Order own tp51 option mismatch has=%v:\n%s", has, svc)
			}
			itest := readFile(t, filepath.Join(root, "app", "api", "service", "order_integration_test.go"))
			targetCreateOpt := `orm.WithTP51Timestamps[model.User]()`
			if has := strings.Contains(itest, `orm.New[model.User](db, orm.WithTP51Timestamps[model.User]()).Create`); has != tc.wantTargetOpt {
				t.Fatalf("integration test target create mismatch has=%v:\n%s", has, itest)
			}
			if !tc.wantTargetOpt && strings.Contains(itest, `model.User](db, `+targetCreateOpt) {
				t.Fatalf("integration test should not add target option:\n%s", itest)
			}
		})
	}
}
