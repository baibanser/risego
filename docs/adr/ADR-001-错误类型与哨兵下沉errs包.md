# ADR-001：错误类型与哨兵下沉至 `errs` 包

- 状态：已采纳
- 日期：2026-12-11
- 影响文档：02、03、04、06

## 背景

总纲 §8.4 规定 `orm.Find` 未命中返回 `risego.ErrNotFound`；总纲 §3.4 分层规则 1 规定 `database`/`orm`/`validate`/`cache`/`queue` MUST NOT 依赖根包 `risego`。两条规则互斥：`orm` 返回根包哨兵必须 import 根包，depguard 会在 CI 直接失败。总纲 §5.2 把错误类型与哨兵放在 `package risego`，未预见到此冲突（2026-12-11 审查 P0-1）。

## 选项

1. **豁免分层规则**：允许 `orm`/`database` import 根包仅引用错误哨兵。分层规则出现例外，depguard 规则复杂化，例外会被复制蔓延。
2. **错误类型下沉独立包 `errs`（第 0 层）**，根包 re-export 保持公开用法不变。
3. `orm` 自定义 `ErrNotFound`，HTTP 层再映射。组件间哨兵分裂，`errors.Is` 判定成本上升。

## 结论

选 2：新增 `github.com/baibanser/risego/v2/errs`，零框架依赖，被任何包引用；`Error` 类型、8 个框架哨兵、组件哨兵（`ErrMiss/ErrUniqueViolation/ErrDeadlock`）实体均在 `errs`；根包 `risego` 以 `var ErrNotFound = errs.ErrNotFound` re-export，总纲 §5.2 展示的用法不变。depguard 增加 `errs` 第 0 层规则。

## 影响

- `database`/`orm`/`validate`/`cache`/`queue` 全部改返回 `errs.*`。
- 根包公开 API 无变化（re-export）。
- 文档 02 分层图增第 0 层；文档 06 全文按此改写。
