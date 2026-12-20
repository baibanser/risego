package openapi_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/openapi"
)

func TestValidateRouter(t *testing.T) {
	reg := openapi.NewDocument(openapi.Info{Title: "t"})
	if err := reg.ValidateRouter(nil); err == nil {
		t.Fatal("nil router 应报错")
	}
	_ = reg.Add("GET", "/users/{id}", openapi.OperationSpec{})
	_ = reg.Add("POST", "/users", openapi.OperationSpec{})

	// 仅注册了 GET /users/{id} → 报缺失 POST /users
	app := risego.New()
	var rt *risego.Router
	app.Routes(func(r *risego.Router) {
		rt = r
		r.Get("/users/{id}", func(c *risego.Context) error { return nil })
	})
	err := reg.ValidateRouter(rt)
	if err == nil || !strings.Contains(err.Error(), "POST /users") {
		t.Fatalf("缺失路由应报错: %v", err)
	}
	app2 := risego.New()
	var rt2 *risego.Router
	app2.Routes(func(r *risego.Router) {
		rt2 = r
		r.Get("/users/{id}", func(c *risego.Context) error { return nil })
		r.Post("/users", func(c *risego.Context) error { return nil })
	})
	if err := reg.ValidateRouter(rt2); err != nil {
		t.Fatalf("路由齐备应通过: %v", err)
	}
}
