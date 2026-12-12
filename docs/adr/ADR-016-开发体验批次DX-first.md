# ADR-016：开发体验批次（DX-first：form 报错化 / 路由承诺落地 / doctor 扩展）

- 状态：已采纳
- 日期：2026-12-12（v1.4.0 第一梯队 A「应用开发体验」）
- 影响文档：03、06、audit、cmd/rise、cli

## 背景

规划文档（v1.4.0 A 方向）列出四项 DX 缺口：form 绑定复杂类型静默丢弃、
文档 03 已承诺但未落地的路由 API（ParamUUID / Resource 子集注册 /
WithTrailingSlashRedirect）、ToHTTPHandler 无法正确实现、doctor 仅有基础
检查。审计 F-10/F-12 登记了其中两项。

## 决策

1. **form 绑定报错化 + 复杂类型矩阵**（docs/03 §8.1 新增第 4 条）：
   - time.Time/\*time.Time = RFC3339（与 JSON 路径语义对齐）；嵌套 struct =
     展平递归（自带标签 fail-fast 报错）；切片 = 重复键（不做逗号拆分）；
     数组 = 精确长度；map/func/chan = 422 报错。
   - **报错化替代静默丢弃**：探查证实全仓零依赖旧行为，影响面≈0。
   - **Bind 解析错误 500 → 422**：对齐 docs/06 §4 invalid_argument 契约
     （此前 `errs.Wrap` 默认 Status=500，属契约违背而非设计）。
2. **Resource 子集注册 = 方法集断言**（参数放宽为 `any`）：接口参数下具体
   类型必然实现全部五方法，反射无法区分占位与真实实现；五个小接口逐一
   断言保持调用形式 `r.Resource("/users", ctrl)` 不变。零方法集注册期
   panic（快速失败哲学）。**前置**：405 包络（兜底 handler 自研段匹配，
   ServeMux 原生 405 被 "/" 兜底屏蔽）——未注册方法响应 405 + Allow 头
   而非 404/501 混乱。
3. **ParamUUID 签名修订为 `(string, error)`**（审计 F-10 关闭）：冻结签名
   `(string)` 无法走统一错误包络；非法/缺失 → `errs.ErrInvalid`（422）；
   不引第三方 UUID 依赖（正则校验 8-4-4-4-12）。
4. **WithTrailingSlashRedirect 落地**（审计 F-12 关闭）：App Option 默认
   关闭；兜底 handler 内实现（301 保留 query；根路径除外）。保持承诺的
   301 语义（需保留方法的场景文档提示 308 自行评估）。
5. **ToHTTPHandler 从文档移除**：冻结签名 `(mw, h) http.Handler` 在无 App
   上下文时无法正确实现（缓冲/errorHandler/requestID 均为 App 内部）；
   自由函数只能做残缺版。net/http 互操作保留 `WrapHTTP` 单方向；
   Middleware+Handler → http.Handler 场景经 `(*App).Handler()` 达成。
   docs/03 §10.4/§12 #44 同步修订。
6. **doctor 五旗标**（--database/--redis/--config/--security/--environment）：
   强制项（--database/--redis 缺配置即失败）区别于既有「env 有则查」；
   --config 复用 config.Check 与抽出的 `cli.CheckEnv`（config:check 行为
   不变）；--security 检查 .env 权限与常见密钥长度（值不打印）；
   --environment 为信息输出（RequiredEnv 清单是应用注入的，doctor 无法
   获知，硬检查不可行——定位写入接口注释）。

## 影响

- 公开 API 新增：`Context.ParamUUID`、`WithTrailingSlashRedirect`、
  `cli.CheckEnv`、`RouteInfo.Name`；`Resource` 参数类型放宽为 `any`
  （调用形式不变；api-surface 记录的是符号名，无移除）。
- 行为变更：Bind 解析/绑定错误 500 → 422；Resource 子集语义（未注册
  方法 405）；form 不再静默丢弃。
- GroupOption.Name 落地（route:list 展示分组名，修复 no-op）。
- 拒绝项：ToHTTPHandler App 方法版（用例不明，YAGNI）；ParamUUID 引
  google/uuid；Resource 接口拆分（组合爆炸）。
- 审计 F-10/F-12 关闭；#44 契约修订。
