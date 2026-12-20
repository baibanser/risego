// SeedDefaults 幂等种子（ADR-013 §4）：只增不减，不删除 spec 之外的数据。
package rbac

import (
	"context"
	"sort"

	"github.com/baibanser/risego/v2/database"
)

// SeedDefaults 按角色→权限映射播种（幂等；重复执行不产生重复行）。
// spec = {roleName: [permNames]}；特殊权限值 "*" 表示全量（defaultCan 语义）。
func SeedDefaults(ctx context.Context, db *database.DB, spec map[string][]string) error {
	if err := EnsureTables(ctx, db); err != nil {
		return err
	}
	s := NewStore(db)
	// 稳定顺序（测试与日志可复现）
	roleNames := make([]string, 0, len(spec))
	for r := range spec {
		roleNames = append(roleNames, r)
	}
	sort.Strings(roleNames)
	for _, role := range roleNames {
		perms := append([]string(nil), spec[role]...)
		sort.Strings(perms)
		if err := s.GrantPermission(ctx, role, perms...); err != nil {
			return err
		}
	}
	return nil
}
