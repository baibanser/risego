// Package config 是配置加载（D16）：YAML + 环境变量（前缀 RISEGO_），
// 类型化加载 + 启动期校验；无热更新。
//
// 加载顺序（后者覆盖前者）：
//  1. <dir>/<name>.yaml 文件
//  2. 环境变量 RISEGO_<NAME>_<FIELD>（字段名大写；缺失跳过）
//
// 结构体字段可用 `config:"required"` 标注必填（零值即缺失），
// 未实装的 `config:"-"` 字段跳过。
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"gopkg.in/yaml.v3"
)

// Options 加载选项。
type Options struct {
	Dir       string // 配置目录，默认 "config"
	EnvPrefix string // 环境变量前缀，默认 "RISEGO"
}

// Option 加载选项函数。
type Option func(*Options)

// WithDir 自定义配置目录。
func WithDir(dir string) Option { return func(o *Options) { o.Dir = dir } }

// WithEnvPrefix 自定义环境变量前缀。
func WithEnvPrefix(p string) Option { return func(o *Options) { o.EnvPrefix = p } }

func (o Options) withDefaults() Options {
	if o.Dir == "" {
		o.Dir = "config"
	}
	if o.EnvPrefix == "" {
		o.EnvPrefix = "RISEGO"
	}
	return o
}

// Load 类型化加载（D16）：yaml → T → env 覆盖 → required 校验。
func Load[T any](name string, opts ...Option) (T, error) {
	var zero T
	o := Options{}.withDefaults()
	for _, f := range opts {
		f(&o)
	}
	if name == "" || strings.ContainsAny(name, "/\\") {
		return zero, errs.NewError("invalid_argument", fmt.Sprintf("config: 非法配置名 %q", name))
	}
	rt := reflect.TypeOf(zero)
	if rt == nil {
		return zero, errs.NewError("invalid_argument", "config: 配置类型必须为结构体值类型")
	}
	if rt.Kind() == reflect.Pointer {
		return zero, errs.NewError("invalid_argument",
			fmt.Sprintf("config: 不支持指针泛型 %s，请使用结构体值类型", rt))
	}
	if rt.Kind() != reflect.Struct {
		return zero, errs.NewError("invalid_argument",
			fmt.Sprintf("config: %s 必须为结构体类型", rt))
	}

	// 1. yaml 文件（缺失视为空配置，全部交给 env/零值）
	path := filepath.Join(o.Dir, name+".yaml")
	var out T
	if raw, err := os.ReadFile(path); err == nil { //nolint:gosec // name 已拒绝路径分隔符，path 由受控配置目录拼接
		// v1.7.5：KnownFields(true) 拒绝未知 YAML 字段，拼错键不再静默忽略。
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if derr := dec.Decode(&out); derr != nil && !errors.Is(derr, io.EOF) {
			return zero, errs.Wrap(derr, "invalid_argument",
				fmt.Sprintf("config: %s 解析失败", path))
		}
	} else if !os.IsNotExist(err) {
		return zero, errs.Wrap(err, "internal_error", fmt.Sprintf("config: 读取 %s 失败", path))
	}

	// 2. env 覆盖：RISEGO_<NAME>_<FIELD>（嵌套结构体递归：..._<OUTER>_<INNER>）
	prefix := o.EnvPrefix + "_" + strings.ToUpper(name) + "_"
	rv := reflect.ValueOf(&out).Elem()
	if err := applyEnv(rv, prefix); err != nil {
		return zero, err
	}
	// 3. required 校验（env 覆盖后判定；顶层字段）
	missing := []string{}
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() || f.Tag.Get("config") == "-" {
			continue
		}
		key := prefix + strings.ToUpper(f.Name)
		if f.Tag.Get("config") == "required" && rv.Field(i).IsZero() {
			missing = append(missing, fmt.Sprintf("%s（配置键 %s 或环境变量 %s）", f.Name, name+"."+f.Name, key))
		}
	}
	if len(missing) > 0 {
		return zero, errs.NewError("invalid_argument",
			"config: "+name+" 缺少必填配置: "+strings.Join(missing, "; "))
	}
	return out, nil
}

// MustLoad 同 Load，失败 panic（bootstrap 启动期使用）。
func MustLoad[T any](name string, opts ...Option) T {
	out, err := Load[T](name, opts...)
	if err != nil {
		panic(err)
	}
	return out
}

// Check 供 cli config:check 复用：逐个配置名执行 Load，返回问题列表（空 = 通过）。
// T 用 map[string]any 泛化校验（只验 yaml 可解析与 required tag 不可用——
// 泛化路径下 required 依赖具体类型，故 Check 仅做语法与存在性校验）。
func Check(dir string, names ...string) []string {
	var problems []string
	for _, name := range names {
		if name == "" || strings.ContainsAny(name, "/\\") {
			problems = append(problems, fmt.Sprintf("非法配置名 %q", name))
			continue
		}
		path := filepath.Join(dir, name+".yaml")
		raw, err := os.ReadFile(path) //nolint:gosec // path 由受控配置目录 + 配置名校验后拼接
		if err != nil {
			if os.IsNotExist(err) {
				problems = append(problems, name+".yaml 不存在")
				continue
			}
			problems = append(problems, fmt.Sprintf("%s 读取失败: %v", path, err))
			continue
		}
		var m map[string]any
		if err := yaml.Unmarshal(raw, &m); err != nil {
			problems = append(problems, fmt.Sprintf("%s YAML 解析失败: %v", path, err))
		}
	}
	return problems
}

// Schema 应用显式注册的类型化配置校验扩展（v1.7.0，ADR-025）。
// Name 为标识（如配置名），Validate 返回问题列表（空 = 通过）；由 Bootstrap/CLI
// 显式传入，不使用全局注册表。
type Schema struct {
	Name     string
	Validate func(dir string) []string
}

// CheckWithSchemas 在 Check（语法/存在性）基础上追加应用类型化校验。
func CheckWithSchemas(dir string, names []string, schemas ...Schema) []string {
	problems := Check(dir, names...)
	for _, s := range schemas {
		if s.Validate == nil {
			continue
		}
		label := s.Name
		if label == "" {
			label = "schema"
		}
		for _, p := range s.Validate(dir) {
			if p == "" {
				continue
			}
			problems = append(problems, label+": "+p)
		}
	}
	return problems
}

// applyEnv 递归处理环境变量覆盖（v1.7.5：支持嵌套结构体与环境变量覆盖 time.Duration）。
func applyEnv(rv reflect.Value, prefix string) error {
	rt := rv.Type()
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() || f.Tag.Get("config") == "-" {
			continue
		}
		fv := rv.Field(i)
		key := prefix + strings.ToUpper(f.Name)
		if v, ok := os.LookupEnv(key); ok {
			if err := setFromString(fv, v, f.Name); err != nil {
				return err
			}
			continue
		}
		if fv.Kind() == reflect.Struct && fv.Type() != reflect.TypeOf(time.Time{}) {
			if err := applyEnv(fv, key+"_"); err != nil {
				return err
			}
		}
	}
	return nil
}

// setFromString 环境变量字符串 → 字段值（string/int/int64/time.Duration/bool/float）。
func setFromString(fv reflect.Value, s, name string) error {
	if fv.Type() == reflect.TypeOf(time.Duration(0)) {
		d, err := time.ParseDuration(s)
		if err != nil {
			return errs.NewError("invalid_argument",
				fmt.Sprintf("config: %s 需要时长（如 5s/200ms），得到 %q", name, s))
		}
		fv.SetInt(int64(d))
		return nil
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(s)
	case reflect.Int, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return errs.NewError("invalid_argument",
				fmt.Sprintf("config: %s 需要整数，得到 %q", name, s))
		}
		fv.SetInt(n)
	case reflect.Bool:
		if s != "true" && s != "false" && s != "1" && s != "0" {
			return errs.NewError("invalid_argument",
				fmt.Sprintf("config: %s 需要布尔值，得到 %q", name, s))
		}
		fv.SetBool(s == "true" || s == "1")
	case reflect.Float64:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return errs.NewError("invalid_argument",
				fmt.Sprintf("config: %s 需要数字，得到 %q", name, s))
		}
		fv.SetFloat(f)
	default:
		return errs.NewError("invalid_argument",
			fmt.Sprintf("config: %s 类型 %s 不支持环境变量覆盖", name, fv.Kind()))
	}
	return nil
}
