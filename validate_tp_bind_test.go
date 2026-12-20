package risego_test

import (
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

type tpBindReq struct {
	Username        string `json:"username" tp:"require|alphaDash|length:4,25"`
	Email           string `json:"email" tp:"require|email"`
	Password        string `json:"password" tp:"require"`
	PasswordConfirm string `json:"password_confirm" tp:"confirm"`
}

func TestBindTPAuthValidate422(t *testing.T) {
	app := risego.New(risego.WithAddr(":0"))
	app.Use(middleware.Recover(), middleware.RequestID())
	app.Routes(func(r *risego.Router) {
		r.Post("/api/v1/tp-users", func(c *risego.Context) error {
			var req tpBindReq
			if err := c.Bind(&req); err != nil {
				return err
			}
			return c.Created("创建成功", map[string]any{"username": req.Username})
		})
	})
	res, env := doReq(t, app, "POST", "/api/v1/tp-users",
		`{"username":"tom_1","email":"a@b.com","password":"secret","password_confirm":"secret"}`)
	if res.StatusCode != 201 || env.Code != "ok" {
		t.Fatalf("合法 tp DTO 应创建成功: status=%d env=%+v", res.StatusCode, env)
	}
	res, env = doReq(t, app, "POST", "/api/v1/tp-users",
		`{"username":"a","email":"bad","password":"secret","password_confirm":"mismatch"}`)
	if res.StatusCode != 422 || env.Code != "invalid_argument" {
		t.Fatalf("非法 tp DTO 应 422 invalid_argument: status=%d env=%+v", res.StatusCode, env)
	}
	fields, ok := env.Data["fields"].([]any)
	if !ok || len(fields) != 3 {
		t.Fatalf("data.fields 应含 3 条字段错误: %+v", env.Data)
	}
	seen := map[string]string{}
	for _, raw := range fields {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("字段明细项应为对象: %+v", raw)
		}
		name, _ := item["field"].(string)
		rule, _ := item["rule"].(string)
		seen[name] = rule
	}
	if seen["username"] != "length" || seen["email"] != "email" || seen["password_confirm"] != "confirm" {
		t.Fatalf("tp 错误字段/规则不符: %+v", fields)
	}
}
