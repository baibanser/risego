package bootstrap

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
)

func doRequest(t *testing.T, app *risego.App, method, target, body string) (*http.Response, string) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	res := rec.Result()
	raw, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	return res, string(raw)
}

func TestMultiModuleRoutesAuthAndFlow(t *testing.T) {
	// New 从 config/catalog.yaml、orders.yaml、database.yaml 加载配置并构造应用。
	unauth, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, target := range []string{"/api/v1/products", "/api/v1/orders"} {
		res, _ := doRequest(t, unauth, http.MethodGet, target, "")
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s 未认证应返回 401，实际 %d", target, res.StatusCode)
		}
	}
	if res, _ := doRequest(t, unauth, http.MethodGet, "/healthz", ""); res.StatusCode != http.StatusOK {
		t.Fatalf("/healthz 应公开 200，实际 %d", res.StatusCode)
	}

	testAuth := risego.Middleware(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.SetUser("test-user")
			return next(c)
		}
	})
	app := buildApp([]risego.Middleware{testAuth})

	// catalog 创建/列表
	res, body := doRequest(t, app, http.MethodPost, "/api/v1/products", `{"name":"book","stock":3}`)
	if res.StatusCode != http.StatusCreated || !strings.Contains(body, `"name":"book"`) {
		t.Fatalf("创建商品失败: status=%d body=%s", res.StatusCode, body)
	}
	if res, body = doRequest(t, app, http.MethodGet, "/api/v1/products", ""); res.StatusCode != http.StatusOK || !strings.Contains(body, `"book"`) {
		t.Fatalf("商品列表失败: status=%d body=%s", res.StatusCode, body)
	}
	// 校验失败 → 422
	if res, _ = doRequest(t, app, http.MethodPost, "/api/v1/products", `{"name":"x","stock":1}`); res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("商品校验失败应 422，实际 %d", res.StatusCode)
	}

	// orders 通过注入的 Catalog 接口协作读取商品名称
	res, body = doRequest(t, app, http.MethodPost, "/api/v1/orders", `{"product_id":1,"quantity":2}`)
	if res.StatusCode != http.StatusCreated || !strings.Contains(body, `"product_name":"book"`) || !strings.Contains(body, `"quantity":2`) {
		t.Fatalf("创建订单失败: status=%d body=%s", res.StatusCode, body)
	}
	if res, body = doRequest(t, app, http.MethodGet, "/api/v1/orders", ""); res.StatusCode != http.StatusOK || !strings.Contains(body, `"product_name":"book"`) {
		t.Fatalf("订单列表失败: status=%d body=%s", res.StatusCode, body)
	}
	if res, _ = doRequest(t, app, http.MethodPost, "/api/v1/orders", `{"product_id":999,"quantity":1}`); res.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在商品下单应 404，实际 %d", res.StatusCode)
	}
}
