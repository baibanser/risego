// Store：RBAC 授权操作与权限查询（ADR-013）。
// roles/permissions 单表走 orm.Repository；复合主键关联表直 SQL。
package rbac

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

// Store RBAC 存储。
type Store struct {
	db    *database.DB
	role  *orm.Repository[Role]
	perm  *orm.Repository[Permission]
	cache *permCache // 可选 TTL 缓存（NewStoreWithCache 启用；nil = 实时查 DB）
}

// NewStore 构造（不自动建表；bootstrap 先行 EnsureTables 或经 migrate 管理）。
// 权限实时查 DB（默认，ADR-013 §3）。
func NewStore(db *database.DB) *Store {
	return &Store{
		db:   db,
		role: orm.New[Role](db),
		perm: orm.New[Permission](db),
	}
}

// NewStoreWithCache 构造并启用权限 TTL 缓存（v1.3.1，ADR-013 预留的性能优化）。
//
// Deprecated: 仅适用于单实例进程且所有写操作共用同一个 Store 实例的场景。
// 缓存为进程内 map，授权/收权/角色变更只会清空本 Store 的缓存；多实例部署或
// 创建多个 Store 实例会造成权限撤销在 TTL 内延迟生效（安全风险）。
// 多实例/多进程必须使用实时查库的 NewStore（或由应用自行实现共享失效机制）。
// 该兼容缓存另有容量上限（最多 4096 条目，超限清理过期条目并淘汰）且返回切片副本，
// 避免内存单调增长与调用方污染共享切片（PERF-02，ADR-103）。
func NewStoreWithCache(db *database.DB, ttl time.Duration) *Store {
	s := NewStore(db)
	s.cache = &permCache{ttl: ttl, entries: map[int64]cacheEntry{}}
	return s
}

// Roles 角色仓储（CRUD/软删除/钩子全量可用）。
func (s *Store) Roles() *orm.Repository[Role] { return s.role }

// Permissions 权限仓储。
func (s *Store) Permissions() *orm.Repository[Permission] { return s.perm }

// q 标识符引号（PostgreSQL 双引号）。
func (s *Store) q(name string) string {
	q, err := database.QuoteIdent(name)
	if err != nil {
		panic(err)
	}
	return q
}

// ph PostgreSQL 占位符（$n）。
func (s *Store) ph(n int) string {
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return "$" + string(b[i:])
}

func (s *Store) execObserved(ctx context.Context, table, sqlStr string, args ...any) (int64, error) {
	tag, err := s.db.ExecObserved(ctx, table, sqlStr, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ignoreConflict 幂等插入后缀。
func (s *Store) ignoreConflict() string {
	return " ON CONFLICT DO NOTHING"
}

// PermissionsForUser 查用户全部权限（多角色聚合；软删除角色排除）。
// 启用 TTL 缓存时（NewStoreWithCache）命中未过期直接返回。
func (s *Store) PermissionsForUser(ctx context.Context, userID int64) ([]string, error) {
	if s.cache != nil {
		if perms, ok := s.cache.get(userID); ok {
			return perms, nil
		}
	}
	perms, err := s.queryPermissions(ctx, userID)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.put(userID, perms)
	}
	return perms, nil
}

// queryPermissions 实时查库（4 表 JOIN）。
func (s *Store) queryPermissions(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryObserved(ctx, "permissions",
		"SELECT DISTINCT p."+s.q("name")+" AS perm FROM "+s.q("permissions")+" p"+
			" JOIN "+s.q("role_permissions")+" rp ON rp."+s.q("permission_id")+" = p."+s.q("id")+
			" JOIN "+s.q("roles")+" r ON r."+s.q("id")+" = rp."+s.q("role_id")+
			" JOIN "+s.q("user_roles")+" ur ON ur."+s.q("role_id")+" = r."+s.q("id")+
			" WHERE ur."+s.q("user_id")+" = "+s.ph(1)+
			" AND r."+s.q("deleted_at")+" IS NULL AND p."+s.q("deleted_at")+" IS NULL", userID)
	if err != nil {
		return nil, wrapKeep(err, "rbac: 权限查询失败")
	}
	defer rows.Close()
	out := make([]string, 0, 8)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, wrapKeep(err, "rbac: 权限查询失败")
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapKeep(err, "rbac: 权限查询失败")
	}
	return out, nil
}

// RoleNamesForUser 查用户全部角色名（观测/审计用）。
func (s *Store) RoleNamesForUser(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryObserved(ctx, "roles",
		"SELECT r."+s.q("name")+" AS role FROM "+s.q("roles")+" r"+
			" JOIN "+s.q("user_roles")+" ur ON ur."+s.q("role_id")+" = r."+s.q("id")+
			" WHERE ur."+s.q("user_id")+" = "+s.ph(1)+
			" AND r."+s.q("deleted_at")+" IS NULL", userID)
	if err != nil {
		return nil, wrapKeep(err, "rbac: 角色查询失败")
	}
	defer rows.Close()
	out := make([]string, 0, 4)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, wrapKeep(err, "rbac: 角色查询失败")
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapKeep(err, "rbac: 角色查询失败")
	}
	return out, nil
}

// GrantPermission 为角色授权（幂等；角色/权限不存在则先创建）。
func (s *Store) GrantPermission(ctx context.Context, roleName string, permNames ...string) error {
	defer s.invalidate()
	roleID, err := s.ensureRole(ctx, roleName)
	if err != nil {
		return err
	}
	for _, pn := range permNames {
		permID, err := s.ensurePermission(ctx, pn)
		if err != nil {
			return err
		}
		_, err = s.execObserved(ctx, "role_permissions", "INSERT INTO "+s.q("role_permissions")+
			" ("+s.q("role_id")+", "+s.q("permission_id")+") VALUES ("+s.ph(1)+", "+s.ph(2)+")"+
			s.ignoreConflict(), roleID, permID)
		if err != nil {
			return wrapKeep(err, "rbac: 授权失败")
		}
	}
	return nil
}

// RevokePermission 收回角色的权限。
func (s *Store) RevokePermission(ctx context.Context, roleName, permName string) error {
	defer s.invalidate()
	_, err := s.execObserved(ctx, "role_permissions", "DELETE FROM "+s.q("role_permissions")+
		" WHERE "+s.q("role_id")+" = (SELECT "+s.q("id")+" FROM "+s.q("roles")+
		" WHERE "+s.q("name")+" = "+s.ph(1)+") AND "+s.q("permission_id")+
		" = (SELECT "+s.q("id")+" FROM "+s.q("permissions")+" WHERE "+s.q("name")+" = "+s.ph(2)+")",
		roleName, permName)
	if err != nil {
		return wrapKeep(err, "rbac: 收权失败")
	}
	return nil
}

// AssignRole 给用户分配角色（幂等）。
func (s *Store) AssignRole(ctx context.Context, userID int64, roleName string) error {
	defer s.invalidate()
	roleID, err := s.ensureRole(ctx, roleName)
	if err != nil {
		return err
	}
	_, err = s.execObserved(ctx, "user_roles", "INSERT INTO "+s.q("user_roles")+
		" ("+s.q("user_id")+", "+s.q("role_id")+") VALUES ("+s.ph(1)+", "+s.ph(2)+")"+
		s.ignoreConflict(), userID, roleID)
	if err != nil {
		return wrapKeep(err, "rbac: 分配角色失败")
	}
	return nil
}

// RevokeRole 收回用户角色。
func (s *Store) RevokeRole(ctx context.Context, userID int64, roleName string) error {
	defer s.invalidate()
	_, err := s.execObserved(ctx, "user_roles", "DELETE FROM "+s.q("user_roles")+
		" WHERE "+s.q("user_id")+" = "+s.ph(1)+" AND "+s.q("role_id")+
		" = (SELECT "+s.q("id")+" FROM "+s.q("roles")+" WHERE "+s.q("name")+" = "+s.ph(2)+")",
		userID, roleName)
	if err != nil {
		return wrapKeep(err, "rbac: 收回角色失败")
	}
	return nil
}

// invalidate 写操作后清空权限缓存（保守策略：角色→多用户扩散，ADR-013 预留）。
func (s *Store) invalidate() {
	if s.cache != nil {
		s.cache.clear()
	}
}

// ensureRole 幂等取角色 ID（存在取 ID；不存在建行）。
func (s *Store) ensureRole(ctx context.Context, name string) (int64, error) {
	rows, err := s.db.QueryObserved(ctx, "roles", "SELECT "+s.q("id")+" FROM "+s.q("roles")+
		" WHERE "+s.q("name")+" = "+s.ph(1), name)
	if err != nil {
		return 0, wrapKeep(err, "rbac: 角色查询失败")
	}
	ok := rows.Next()
	var id int64
	var scanErr error
	if ok {
		scanErr = rows.Scan(&id)
	}
	if !ok {
		scanErr = rows.Err()
	}
	rows.Close()
	if scanErr != nil {
		return 0, wrapKeep(scanErr, "rbac: 角色查询失败")
	}
	if ok {
		return id, nil
	}
	_, err = s.execObserved(ctx, "roles", "INSERT INTO "+s.q("roles")+" ("+s.q("name")+") VALUES ("+s.ph(1)+")"+
		s.ignoreConflict(), name)
	if err != nil {
		return 0, wrapKeep(err, "rbac: 建角色失败")
	}
	return s.ensureRole(ctx, name)
}

// ensurePermission 幂等取权限 ID。
func (s *Store) ensurePermission(ctx context.Context, name string) (int64, error) {
	rows, err := s.db.QueryObserved(ctx, "permissions", "SELECT "+s.q("id")+" FROM "+s.q("permissions")+
		" WHERE "+s.q("name")+" = "+s.ph(1), name)
	if err != nil {
		return 0, wrapKeep(err, "rbac: 权限查询失败")
	}
	ok := rows.Next()
	var id int64
	var scanErr error
	if ok {
		scanErr = rows.Scan(&id)
	}
	if !ok {
		scanErr = rows.Err()
	}
	rows.Close()
	if scanErr != nil {
		return 0, wrapKeep(scanErr, "rbac: 权限查询失败")
	}
	if ok {
		return id, nil
	}
	_, err = s.execObserved(ctx, "permissions", "INSERT INTO "+s.q("permissions")+" ("+s.q("name")+") VALUES ("+s.ph(1)+")"+
		s.ignoreConflict(), name)
	if err != nil {
		return 0, wrapKeep(err, "rbac: 建权限失败")
	}
	return s.ensurePermission(ctx, name)
}
