# ADR-013：RBAC 表约定与 Policy 集成

- 状态：已采纳
- 日期：2026-12-12（v1.3.0）
- 影响文档：04、auth/rbac、middleware

## 背景

总纲 §1.4 将 RBAC 移出 v1（v1.2 起）。现状：Policy 机制（auth.Can/SetCanFunc）
与 RequirePermission 已就绪，但 TokenAuth 装配的 Principal.Permissions 为空，
defaultCan 恒 false——**无开箱即用的权限来源**。

## 表结构约定（v1.3 冻结）

```
roles               id PK、name UNIQUE、description、created_at/updated_at、deleted_at
permissions         id PK、name UNIQUE（action 格式 "模块.操作"）、description、同上
role_permissions    role_id、permission_id、PK(role_id, permission_id)
user_roles          user_id（指向应用 users 表）、role_id、PK(user_id, role_id)
```

- **不加 FK 约束**：user_id 引用应用表（框架不假设其结构）；关联完整性由应用层
  维护——换取跨方言可移植（SQLite 无 PRAGMA foreign_keys 依赖）与删除顺序自由。
- 软删除仅 roles/permissions（关联表物理行，随宿主软删除在查询层排除）。

## 关键决策

1. **权限实时查 DB，不进 JWT**：吊销即时生效；每次请求一条 JOIN 查询
   （性能优化：TTL 缓存留待后续 minor 评估）。
2. **零配置打通**：`rbac.Middleware(issuer, store)` = Token 语义 + 自动查表装配
   Principal.Permissions → RequirePermission/defaultCan 零改动生效，无需 SetCanFunc。
3. **复合主键关联表不走 orm**：orm meta 仅支持单列主键（ADR-011 结构）——
   role_permissions/user_roles 直 SQL（方言分支：PG ON CONFLICT / MySQL ON DUPLICATE
   KEY / SQLite INSERT OR IGNORE）。
4. **种子只增不减**：SeedDefaults 幂等（ON CONFLICT DO NOTHING），不删除 spec 之外
   的数据（删除属破坏性操作，由应用自行处理）。
5. **权限查询失败 → 500**：不静默降级（总纲 S 系列原则）。

## 范围边界

- users 表由应用定义（框架不生成）；user_roles.user_id 类型约定 int64（对应
  Principal.ID int64）。
- 权限名约定 `模块.操作`（如 user.update）；`*` 仅作为角色权限值表示全量
  （defaultCan 已支持）。
