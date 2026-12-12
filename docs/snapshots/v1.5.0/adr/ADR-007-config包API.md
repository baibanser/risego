# ADR-007：config 包 API（D16 实装）

- 状态：已采纳
- 日期：2026-12-11（v1.1.0）
- 影响文档：02 §10、docs/02 §8（生成项目 config/*.yaml 生效）、cli config:check

## 背景

D16 规定配置 = YAML + 环境变量（前缀 `RISEGO_`）、类型化加载 + 启动期校验、无热更新，
但 v1.0.x 未实装 `config` 包——生成项目的 `config/*.yaml` 为占位死文件，
实际生效的只有环境变量。

## 选项

1. **包级泛型函数 `config.Load[T](name, opts...)`**：yaml → T → env 覆盖 → required 校验。
2. Viper 类配置库。重依赖、能力远超 D16 边界（热更新/远程配置），违背 P4/依赖纪律。
3. map[string]any 弱类型加载。违背类型安全目标（总纲 §17）。

## 结论

选 1：

```text
type DatabaseConfig struct {
	DSN      string `config:"required"`
	MaxConns int    `yaml:"max_conns"`
}

dbCfg := config.MustLoad[DatabaseConfig]("database")   // bootstrap 启动期
cfg, err := config.Load[DatabaseConfig]("database", config.WithDir(dir))
```

- 顺序：yaml → **env 覆盖**（`RISEGO_<NAME>_<FIELD>`，字段名大写）→ required 校验。
- required 经 `config:"required"` tag；`config:"-"` 跳过 env 覆盖与校验。
- `Check(dir, names...)` 供 cli `config:check` 复用（yaml 语法 + 存在性）。
- 无热更新（D16）：运行期不重读。

## 影响

- `cli.Options` 增 `ConfigDir`；`config:check` 逐 yaml 校验。
- starter 模板 bootstrap 接线 `config.MustLoad[DatabaseConfig]("database")`；
  env `RISEGO_DATABASE_DSN` 覆盖优先，既有部署不受影响。
- 新增 direct 依赖 `gopkg.in/yaml.v3`。
