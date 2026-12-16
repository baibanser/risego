# ADR-015：API 兼容性门禁（api-surface diff，移除即失败）

- 状态：已采纳
- 日期：2026-12-12（v1.3.4，Q10）
- 影响文档：05 §8、internal/apisurface、ci.yml、llms.txt、release-checklist

## 背景

docs/05 §8 政策要求「v1.0 后 minor 不破坏；API 变更 MUST 附 ADR」，但 CI 只校验
「api-surface.json 再生成无 diff」——只能证明清单与代码一致，不能证明新版本
兼容旧版本。v1.1.0 / v1.1.2 实际发生过 minor BREAKING（各附 ADR-008/011），
缺机械化拦截。审计 G-6b 登记：api-surface.json diff 作为兼容性检查项。

## 选项

1. `gorelease` 接入 CI。已停止积极维护（x/exp 归档态），且依赖模块代理语义。
2. `apidiff`（同 x/exp）接入。能做语义级签名比对，但 CI 编排复杂（需双版本
   checkout），v1.4 再评估。
3. **自研 `apisurface -diff`**：基线 JSON vs 当前扫描的导出符号集合比对，
   移除/改名即失败；新增仅报告。

## 结论

选 3（v1.3.4 落地），语义级比对留 v1.4 评估 apidiff 补强。

- **机检范围（v1.7.9 升级，ADR-034）**：导出符号集合的移除/改名（types/funcs/vars/consts/methods，
  方法带接收者），以及 `api-surface.json` 的 `signatures` 语义签名（函数/方法参数与返回类型、
  类型定义/字段、接口方法、泛型参数/约束、变量/常量类型与值）变更；无 signatures 的旧基线
  在首次升级时仅提示并跳过语义比较，新基线起生效。签名不兼容与移除/改名同样触发门禁失败。
- **基线选择**：PR = `git merge-base <pr.base.sha> HEAD`；push main =
  上个 tag（`git describe --abbrev=0 --tags`，无 tag 回退 `HEAD~1`）。
  兼容性语义是「相对上一次发布/合流点」，不是 HEAD~1。
- **逃生口**：`API_SURFACE_ALLOW_REMOVALS=1` 仅报告不阻塞——供有 ADR 与
  CHANGELOG 迁移说明的有意 BREAKING 使用；每次使用必须在 PR 描述引用 ADR。
- CI 步骤：quality job `fetch-depth: 0`，在「再生成无 diff」之后执行
  `-diff`。`再生成无 diff` 证明清单忠实于代码；`-diff` 证明公开面向后兼容。

## 影响

- `internal/apisurface` 新增 `-diff` 模式（复用 scan/排序/序列化，零新依赖）。
- ci.yml quality job checkout `fetch-depth: 0` + 新门禁步骤。
- docs/05 §8 追加第 5 条（流程指向）；release-checklist 门禁清单加项；
  llms.txt 的 api-surface 语义说明更新（每次变更再生成 + PR diff 门禁）。
- 历史例外追认：v1.1.0 / v1.1.2 的 minor BREAKING 均附 ADR-008/011 与
  CHANGELOG 迁移说明，符合本门禁的逃生口语义；§8 第 2 条在 v1.x 期间的
  实际执行口径为「附 ADR + 迁移说明的 minor BREAKING 例外可接受」。
