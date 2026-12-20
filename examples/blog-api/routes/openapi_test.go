package routes_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/examples/blog-api/routes"
)

func noopMW(h risego.Handler) risego.Handler { return h }

func TestOpenAPIRoutesConsistent(t *testing.T) {
	app := risego.New()
	var rt *risego.Router
	app.Routes(func(r *risego.Router) {
		rt = r
		routes.Register(r, noopMW, nil, nil)
	})
	reg := routes.OpenAPI()
	if err := reg.ValidateRouter(rt); err != nil {
		t.Fatalf("OpenAPI 登记与路由不一致: %v", err)
	}
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"/api/v1/users/{id}"`) {
		t.Fatalf("openapi.json 响应异常: %d %s", rec.Code, rec.Body.String())
	}
}
