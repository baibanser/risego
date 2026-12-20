//go:build integration

package bootstrap

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/examples/multi-module/database/migrations"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/migrate"
)

func TestMultiModuleORMWithPostgres(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool) // 默认严格读取范围（ADR-086）
	t.Cleanup(db.Close)
	if err := migrate.NewRunner(db, nil).Migrate(ctx, migrations.All()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	unauth := NewWithDB(db)
	if res, _ := doRequest(t, unauth, http.MethodGet, "/api/v1/products", ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未认证应 401，实际 %d", res.StatusCode)
	}

	auth := risego.Middleware(func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.SetUser("pg-test-user")
			return next(c)
		}
	})
	app := buildAppWithDB(db, []risego.Middleware{auth})

	res, body := doRequest(t, app, http.MethodPost, "/api/v1/products", `{"name":"pg-book","stock":3}`)
	if res.StatusCode != http.StatusCreated || !strings.Contains(body, `"name":"pg-book"`) {
		t.Fatalf("创建商品失败: status=%d body=%s", res.StatusCode, body)
	}
	var created struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.Data.ID == 0 {
		t.Fatalf("解析商品响应失败: %v body=%s", err, body)
	}
	productID := created.Data.ID

	if res, body = doRequest(t, app, http.MethodGet, "/api/v1/products", ""); res.StatusCode != http.StatusOK || !strings.Contains(body, `"pg-book"`) {
		t.Fatalf("商品列表失败: status=%d body=%s", res.StatusCode, body)
	}
	if res, _ = doRequest(t, app, http.MethodPost, "/api/v1/products", `{"name":"x","stock":1}`); res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("校验失败应 422，实际 %d", res.StatusCode)
	}

	orderBody := `{"product_id":` + strconvFormatInt(productID) + `,"quantity":2}`
	res, body = doRequest(t, app, http.MethodPost, "/api/v1/orders", orderBody)
	if res.StatusCode != http.StatusCreated || !strings.Contains(body, `"product_name":"pg-book"`) || !strings.Contains(body, `"quantity":2`) {
		t.Fatalf("创建订单失败: status=%d body=%s", res.StatusCode, body)
	}
	if res, body = doRequest(t, app, http.MethodGet, "/api/v1/orders", ""); res.StatusCode != http.StatusOK || !strings.Contains(body, `"product_name":"pg-book"`) {
		t.Fatalf("订单列表失败: status=%d body=%s", res.StatusCode, body)
	}
	if res, _ = doRequest(t, app, http.MethodPost, "/api/v1/orders", `{"product_id":999999,"quantity":1}`); res.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在商品下单应 404，实际 %d", res.StatusCode)
	}
}

func strconvFormatInt(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
