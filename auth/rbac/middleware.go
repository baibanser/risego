// rbac.Middleware（ADR-013 §2）：Token 认证 + 自动查表装配 Principal.Permissions——
// RequirePermission/defaultCan 零配置生效。
package rbac

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/middleware"
)

// Middleware Token 认证 + RBAC 权限装配（替代 TokenAuth 使用）。
// Principal.ID > 0 时查 PermissionsForUser（实时查 DB，吊销即时生效）；
// ID = 0（非数字 sub，如服务账号）跳过查表。查询失败 → 500（不静默）。
func Middleware(issuer *auth.TokenIssuer, store *Store) risego.Middleware {
	return middleware.TokenAuthWithEnrich(issuer, func(c *risego.Context, p *auth.Principal) error {
		if p.ID <= 0 {
			return nil
		}
		perms, err := store.PermissionsForUser(c, p.ID)
		if err != nil {
			return err
		}
		p.Permissions = perms
		return nil
	})
}
