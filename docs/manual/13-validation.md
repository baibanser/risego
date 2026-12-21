# 第 14 章 验证

RiseGo 把验证拆成两层：以 `go-playground/validator` 为权威实现的 `validate` 包负责结构体标签，以及把 ThinkPHP 风格字符串规则、场景与消息适配到同一套 `*validate.Errors` 的 TP 兼容层。两层共用字段名、错误结构与 i18n 机制；`Context.Bind` 在绑定后自动执行验证，失败统一映射为 422。

## 本章解决什么

- 用结构体标签描述新代码的必填、长度、格式与取值范围。
- 迁移期保留 TP5.1 的规则串、`require|email` 语法与场景组合，但收敛到不可变 `RuleSet`。
- 用实例级 `WithRule` 注入 `unique`/`requireCallback` 等依赖数据库或上下文的规则，避免全局注册。
- 让校验失败返回结构化字段明细（`data.fields`）并支持多语言消息。
- 区分"字段校验失败"与"系统错误"，避免把数据库异常伪装成 422。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 规则定义 | `Validate::make(['name' => 'require|max:30'])` | 结构体 `validate:"required,max=30"` 标签（主路径） | 逗号分隔参数；管道串不适用于 `validate` 标签 |
| 字符串规则 | `Validate::rule()` 动态拼接 | `validate.FromRulesE(map[string]string)` | 返回 `(*RuleSet, error)`；未知规则明确报错 |
| 场景 | `scene('edit')` 方法 | `RuleSet.Scene("edit").Only(...).Append(...).Remove(...)` | 每次返回新副本，原对象可并发复用 |
| 自定义消息 | `$validate->message([...])` | `WithMessages` 或 `RuleSet.Messages` | 支持 `field.rule`/`rule` 两级键与 `:attribute`/`:1` 占位符 |
| unique 等回调 | 验证器内置 `unique` 规则 | `validate.New(validate.WithRule("unique", fn))` 实例注入 | 包不 import database/orm；未注入时返回 `invalid_argument` |
| 自动验证 | 控制器手工 `$validate->check()` | `ctx.Bind(&dto)` 绑定后自动验证 | 绑定来源由 Content-Type 决定，单一来源不合并 |
| 错误响应 | `getError()` 字符串 | `*validate.Errors` → 422 `invalid_argument`，`data.fields` 明细 | 判定用 `errors.As(err, &validate.Errors{})` |
| 多语言 | 验证器消息数组 | `lang.Translator` + `validate.<rule>` 码 | 与错误码共用 i18n 机制 |

TP5.1 的典型验证器写法如下，迁移时保留语义、替换实现：

```php
<?php
// TP5.1：Validate::make + 场景 + 自定义消息
$validate = Validate::make([
    'username' => 'require|alphaDash|length:4,25',
    'email'    => 'require|email',
]);
$validate->message(['email.require' => '邮箱不能为空']);
if (!$validate->scene('create')->check($data)) {
    return $validate->getError();
}
```

## RiseGo 用法

### 14.1 结构体标签主路径与 Bind 自动验证

新代码优先用 `validate` 标签。字段名优先级是 `json` → `form` → Go 字段名，错误字段名与请求字段对齐。`Context.Bind` 按 Content-Type 选择单一来源（JSON / 表单 / query），绑定成功后调用结构体验证。

```go
package validationdoc

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// SignupReq 使用 go-playground 标签；参数是逗号分隔（不是管道）。
type SignupReq struct {
	Username string `json:"username" validate:"required,max=30"`
	Email    string `json:"email"    validate:"required,email"`
	Age      int    `json:"age"      validate:"gte=0,lte=150"`
}

// NewSignupApp 展示 Bind 自动验证；校验失败由框架映射为 422。
func NewSignupApp() *risego.App {
	app := risego.New(risego.WithAddr(":8080"))
	app.Use(middleware.Recover())
	app.Routes(func(r *risego.Router) {
		r.Post("/api/v1/signup", func(c *risego.Context) error {
			var req SignupReq
			if err := c.Bind(&req); err != nil {
				return err // *validate.Errors → 422 invalid_argument
			}
			return c.Created("创建成功", map[string]string{"username": req.Username})
		})
	})
	return app
}
```

内置中文消息由 `msgs` 表提供：`required` → "不能为空"、`min`/`max` → 长度提示、`email`、`uuid`、`oneof`、`url`。未知标签回退为 `字段名 校验失败(参数)`。标签解析失败属于静态配置错误，构造期 fail-fast，不静默跳过。

### 14.2 TP 兼容层：tp 标签与 FromRulesE

迁移期可用 `tp:"..."` 标签或 `FromRulesE` 字符串规则 map。同一字段同时有 `validate` 与 `tp` 标签时 `validate` 优先（含 `validate:"-"`）。`tp` 标签只检查顶层导出字段，跨字段规则按同结构体字段的 Go/json/form 名解析。

```go
package validationrules

import "github.com/baibanser/risego/v2/validate"

// BuildRules 展示 TP 规则串 → 不可变 RuleSet；未知规则返回错误，不 panic。
func BuildRules() (*validate.RuleSet, error) {
	base, err := validate.FromRulesE(map[string]string{
		"username": "require|alphaDash|length:4,25",
		"email":    "require|email",
		"status":   "require|in:1,2,3",
	})
	if err != nil {
		return nil, err
	}
	// Scene/Only/Append/Remove/Messages 均返回新副本，可并发复用。
	edit := base.Scene("edit").
		Only("email", "status").
		Append("email", "max:64").
		Messages(map[string]string{
			"email.require": "邮箱不能为空",
			"status.in":     "状态必须是 :1 之一",
		})
	return edit, nil
}

// CheckMap 执行校验；返回 *validate.Errors 表示字段校验失败。
func CheckMap(rs *validate.RuleSet, data map[string]any) error {
	return rs.ValidateMap(data)
}
```

已支持的 TP 规则（`validate/tp_rules.go`）：`require`/`number`/`integer`/`float`/`boolean`/`email`/`array`/`accepted`/`alpha`/`alphaNum`/`alphaDash`/`chs`/`chsAlpha`/`chsAlphaNum`/`chsDash`/`url`/`ip`/`mobile`/`idCard`/`zip`/`macAddr`/`activeUrl`/`in`/`notIn`/`between`/`notBetween`/`length`/`max`/`min`/`confirm`/`different`/`eq`/`egt`/`gt`/`elt`/`lt`/`date`/`dateFormat`/`regex`/`after`/`before`/`afterWith`/`beforeWith`/`requireIf`/`requireWith`。别名如 `require`→`required`、`in`→`oneof`、`same/=`→`eq`。非 `require` 规则在空值上跳过（TP 惯例），`dateFormat` 把 PHP `date()` token 转成 Go layout，`regex` 支持 `i/m/s` 标志（`u` 忽略，Go 正则默认 UTF-8）。

`validate.FromRules` 是历史兼容入口，未知规则会 panic；新代码与迁移代码都应使用 `FromRulesE`。

### 14.3 实例级自定义规则与 WithValidator

`unique`/`requireCallback` 需要外部依赖，必须由应用层通过实例 `Validator` 的 `WithRule` 注入；`validate` 包不 import `database`/`orm`。`WithValidator` 把该实例注入 `Context.Bind`，未注入时使用包级默认实例；多 App 各自持有实例，互不污染。

```go
package validationcustom

import (
	"context"
	"errors"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/validate"
)

type UserReq struct {
	Email string `json:"email" tp:"require|email|unique:users,email"`
}

// NewAppWithUnique 注入 unique 回调与自定义消息。
func NewAppWithUnique() *risego.App {
	v := validate.New(
		validate.WithRule("unique", func(ctx context.Context, value any, param string, data map[string]any) error {
			// 真实项目在此用 ctx 查询数据库；data 是本次校验数据的浅拷贝（只读约定）。
			if value == "taken@example.com" {
				return errors.New("邮箱已被占用")
			}
			return nil
		}),
		validate.WithMessages(map[string]string{
			"email.unique": "邮箱 :2 已注册",
		}),
	)
	return risego.New(risego.WithAddr(":8080"), risego.WithValidator(v))
}
```

`RuleFunc` 的返回语义是关键边界：

- 返回 `nil`：通过。
- 返回普通 `error`：字段校验失败，错误文本作为默认消息（可被 `WithMessages` 覆盖）。
- 返回 `*errs.Error` 或 `context.Canceled`/`context.DeadlineExceeded`：系统错误原样向上传播，映射为 500/`client_closed`，不伪装成 422 字段错误。

`WithRule` 在构造期校验规则名：空名、含 `|`、`:` 或空白、与内置规则/别名冲突、重复注册、nil 回调均 panic。这是显式配置错误，不是运行时可恢复状态。

### 14.4 错误结构与响应

校验失败返回 `*validate.Errors`，其 `Fields` 为 `[]FieldError{Field, Rule, Message}`。默认错误处理器把它映射为 422 `invalid_argument`，`message` 为首个字段错误摘要，`data.fields` 携带全部明细。业务代码用 `errors.As` 判定：

```text
var ve *validate.Errors
if errors.As(err, &ve) {
    // 逐字段处理；ve.Len() 给出字段错误数
}
```

字段消息查找顺序：实例消息（`field.rule` → `rule`）→ 内置默认消息。占位符 `:attribute` 替换为字段名，`:rule` 与 `:1`/`:2` 替换为规则参数。i18n 阶段对 `*errs.Error` 用 `code`，对字段错误用 `validate.<rule>` 码（见 `docs/06` §8 与 `methods.go`）。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"
    - 没有验证器类与 `$this->validate()` 调用：`validate` 是独立包，实例通过 `WithValidator` 显式注入 App，不存在全局验证器注册表。
    - `validate` 标签与 `tp` 标签语法不同：前者逗号分隔（`required,max=30`），后者管道分隔（`require|max:30`）；同一字段并存时 `validate` 优先。
    - `FromRules` 已 Deprecated（未知规则 panic）：迁移必须收敛到 `FromRulesE`，它返回明确错误而不是在运行时炸掉。
    - `unique`/`requireCallback` 不再由框架内置：必须通过 `WithRule` 注入闭包；未注入时 `FromRulesE`/`ValidateMap` 返回 `invalid_argument`，不是静默放行。
    - 场景不是可变对象：`Scene`/`Only`/`Append`/`Remove`/`Messages` 每次返回新 `RuleSet`，不要期望原对象被修改。
    - 校验失败与系统错误必须分开：自定义规则返回 `*errs.Error` 会传播为 500，返回普通 `error` 才是 422 字段错误；把数据库异常转成字符串消息会掩盖故障。
    - 字段名来自 `json`/`form` 标签而非 TP 字段名数组；旧码依赖中文字段名时需显式配置消息。

## 常见错误与排查

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `validate: 未支持的 TP 规则 "xxx"` | 规则名不在 `tpRuleAliases`，或未注入 `unique`/`requireCallback` | 改用已支持规则或 `WithRule` 注入；检查拼写 |
| `FromRules` 直接 panic | 历史入口遇未知规则 | 换成 `FromRulesE` 并处理返回的 error |
| 状态码 500 而非 422 | 自定义规则返回了 `*errs.Error` 或 ctx 已取消 | 字段失败返回普通 `error`；系统错误保留 500 |
| `data.fields` 为空 | 错误不是 `*validate.Errors` | 用 `ctx.Bind(&dto)`，不要手工返回字符串错误 |
| 字段名与预期不符 | `validationTagName` 优先取 `json`/`form` 标签 | 调整 DTO 标签或配置 `field.rule` 消息 |
| 自定义消息未生效 | 键名层级不对 | 用 `email.require` 或 `require`，占位符 `:attribute`/`:1` |
| 多 App 消息互相污染 | 误用包级默认实例 | 每个 App 用 `risego.WithValidator(validate.New(...))` |
| 空值字段没有触发 `email` 等规则 | TP 惯例：非 `require` 规则在空值上跳过 | 需要必填时加 `require` 规则 |

## 相关章节

- [第 12 章 错误与日志](11-errors-logging.md)：`*errs.Error` 模型与 422 映射。
- [第 13 章 调试](12-debug.md)：`DevErrorHandler` 如何展开 `fields`。
- [第 15 章 杂项](14-misc.md)：多语言消息与错误码 i18n。
- [第 8 章 数据库](07-database.md)：`unique` 回调中的查询与事务边界。
- 权威参考：`validate/validate.go`、`validate/validator.go`、`validate/tp_rules.go`、`docs/03-API设计规范.md` §9。
