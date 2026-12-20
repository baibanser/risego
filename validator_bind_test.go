package risego_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/validate"
)

type customValidatorReq struct {
	Username string `json:"username" tp:"require|min:3"`
	Email    string `json:"email" tp:"require|email|unique:users,email"`
}

func bindFieldMessages(t *testing.T, env envelope) map[string]map[string]string {
	t.Helper()
	raw, ok := env.Data["fields"].([]any)
	if !ok {
		t.Fatalf("data.fields 缺失或类型错误: %+v", env.Data)
	}
	out := map[string]map[string]string{}
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("fields 项应为对象: %+v", item)
		}
		field, _ := m["field"].(string)
		rule, _ := m["rule"].(string)
		msg, _ := m["message"].(string)
		out[field] = map[string]string{"rule": rule, "message": msg}
	}
	return out
}

func newValidatorBindApp(v *validate.Validator, opts ...risego.Option) *risego.App {
	all := []risego.Option{risego.WithAddr(":0")}
	all = append(all, opts...)
	if v != nil {
		all = append(all, risego.WithValidator(v))
	}
	app := risego.New(all...)
	app.Use(middleware.Recover(), middleware.RequestID())
	app.Routes(func(r *risego.Router) {
		r.Post("/api/v1/validator-users", func(c *risego.Context) error {
			var req customValidatorReq
			if err := c.Bind(&req); err != nil {
				return err
			}
			return c.Created("创建成功", map[string]any{"username": req.Username})
		})
	})
	return app
}

func TestWithValidatorContextBindUsesInjectedInstance(t *testing.T) {
	taken := map[string]bool{"taken@example.com": true}
	var gotCtx context.Context
	v := validate.New(
		validate.WithRule("unique", func(ctx context.Context, value any, param string, data map[string]any) error {
			gotCtx = ctx
			if param != "users,email" {
				return errors.New("unique 参数错误")
			}
			s, _ := value.(string)
			if taken[s] {
				return errors.New("邮箱已被占用")
			}
			return nil
		}),
		validate.WithMessages(map[string]string{
			"username.min": "用户名至少 :1 位",
			"email.unique": "邮箱 :2 已注册",
		}),
	)
	app := newValidatorBindApp(v)

	// 合法请求通过动态注入的 unique 规则。
	res, env := doReq(t, app, "POST", "/api/v1/validator-users",
		`{"username":"alice","email":"new@example.com"}`)
	if res.StatusCode != 201 || env.Code != "ok" {
		t.Fatalf("合法请求应创建成功: status=%d env=%+v", res.StatusCode, env)
	}
	if gotCtx == nil {
		t.Fatal("unique 回调应收到非 nil ctx")
	}

	// 实例消息与实例规则共同生效：username min + email unique。
	res, env = doReq(t, app, "POST", "/api/v1/validator-users",
		`{"username":"ab","email":"taken@example.com"}`)
	if res.StatusCode != 422 || env.Code != "invalid_argument" {
		t.Fatalf("非法请求应 422 invalid_argument: status=%d env=%+v", res.StatusCode, env)
	}
	fields := bindFieldMessages(t, env)
	if fields["username"]["rule"] != "min" || fields["username"]["message"] != "用户名至少 3 位" {
		t.Fatalf("实例字段消息未生效: %+v", fields)
	}
	if fields["email"]["rule"] != "unique" || fields["email"]["message"] != "邮箱 email 已注册" {
		t.Fatalf("注入规则/消息未生效: %+v", fields)
	}

	// 自定义规则返回 *errs.Error 时作为系统错误传播（500），不伪装为 422 字段错误。
	boom := risego.NewError("db.connection_failed", "数据库连接失败")
	vBoom := validate.New(validate.WithRule("unique", func(ctx context.Context, value any, param string, data map[string]any) error {
		return boom
	}))
	appBoom := newValidatorBindApp(vBoom)
	res, env = doReq(t, appBoom, "POST", "/api/v1/validator-users",
		`{"username":"alice","email":"new@example.com"}`)
	if res.StatusCode != 500 || env.Code != "db.connection_failed" {
		t.Fatalf("系统错误传播不符: status=%d env=%+v", res.StatusCode, env)
	}
}

func TestWithValidatorBindDefaultAndMultiAppIsolation(t *testing.T) {
	type basicReq struct {
		Username string `json:"username" tp:"require|min:3"`
	}
	newApp := func(opts ...risego.Option) *risego.App {
		all := []risego.Option{risego.WithAddr(":0")}
		all = append(all, opts...)
		app := risego.New(all...)
		app.Use(middleware.Recover())
		app.Routes(func(r *risego.Router) {
			r.Post("/api/v1/basic-users", func(c *risego.Context) error {
				var req basicReq
				if err := c.Bind(&req); err != nil {
					return err
				}
				return c.Created("创建成功", map[string]any{"username": req.Username})
			})
		})
		return app
	}
	defaultApp := newApp()
	customApp := newApp(risego.WithValidator(validate.New(validate.WithMessages(map[string]string{
		"username.min": "自定义至少 :1 位",
	}))))
	nilApp := newApp(risego.WithValidator(nil))

	body := `{"username":"ab"}`
	res, env := doReq(t, defaultApp, "POST", "/api/v1/basic-users", body)
	if res.StatusCode != 422 {
		t.Fatalf("默认 App 应 422: status=%d env=%+v", res.StatusCode, env)
	}
	if fields := bindFieldMessages(t, env); fields["username"]["message"] != "username 长度不能小于 3" {
		t.Fatalf("未注入 App 应使用默认消息: %+v", fields)
	}

	res, env = doReq(t, customApp, "POST", "/api/v1/basic-users", body)
	if res.StatusCode != 422 {
		t.Fatalf("注入 App 应 422: status=%d env=%+v", res.StatusCode, env)
	}
	if fields := bindFieldMessages(t, env); fields["username"]["message"] != "自定义至少 3 位" {
		t.Fatalf("注入 App 应使用实例消息: %+v", fields)
	}

	// 默认 App 不受其他实例影响；WithValidator(nil) 显式回退包级默认。
	_, env = doReq(t, defaultApp, "POST", "/api/v1/basic-users", body)
	if fields := bindFieldMessages(t, env); fields["username"]["message"] != "username 长度不能小于 3" {
		t.Fatalf("多 App 隔离失败（默认 App 被污染）: %+v", fields)
	}
	res, env = doReq(t, nilApp, "POST", "/api/v1/basic-users", body)
	if res.StatusCode != 422 {
		t.Fatalf("nil 注入 App 应 422: status=%d env=%+v", res.StatusCode, env)
	}
	if fields := bindFieldMessages(t, env); fields["username"]["message"] != "username 长度不能小于 3" {
		t.Fatalf("WithValidator(nil) 应回退默认消息: %+v", fields)
	}
}
