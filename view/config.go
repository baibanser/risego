package view

import (
	"errors"
	"html/template"
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"strings"

	"github.com/baibanser/risego/errs"
)

const (
	defaultDirectory       = "resources/view"
	defaultSuffix          = ".html"
	defaultMaxTemplateSize = 1 << 20 // 1 MiB
	defaultMaxIncludeDepth = 32
	defaultMaxExtendDepth  = 8
	// internalPrefix 预留给语法层注入的内部函数（__rgValue 等），用户不得注册。
	internalPrefix = "__rg"
)

// MissingKeyPolicy 缺失变量的处理策略（对应 html/template missingkey 选项）。
type MissingKeyPolicy int

const (
	// MissingKeyEmpty 缺失变量输出零值，页面不因数据缺失失败（默认）。
	MissingKeyEmpty MissingKeyPolicy = iota
	// MissingKeyError 缺失变量返回渲染错误，用于开发期尽早发现拼写问题。
	MissingKeyError
)

// Config 是模板系统的装配配置。零值经 Default 补齐后可用。
type Config struct {
	// Directory 模板根目录；FS 非 nil 时作为 FS 内的子路径。
	Directory string
	// FS 模板来源；nil 时读取 Directory 指定的磁盘目录。
	// 生产可用 embed.FS，测试可用 fstest.MapFS。
	FS fs.FS
	// Suffix 模板后缀，必须以 "." 开头；默认 ".html"。
	Suffix string
	// MissingKey 缺失变量策略，默认 MissingKeyEmpty。
	MissingKey MissingKeyPolicy
	// DevReload 开发期热重载：每次渲染前比对依赖文件，变化则重建并原子替换。
	// 生产 MUST 关闭。
	DevReload bool
	// MaxTemplateSize 单模板文件字节上限，<=0 时取 1 MiB。
	MaxTemplateSize int64
	// MaxIncludeDepth {include} 展开深度上限，<=0 时取 32。
	MaxIncludeDepth int
	// MaxExtendDepth {extend}/{layout} 继承与布局嵌套深度上限，<=0 时取 8。
	MaxExtendDepth int
	// Globals 启动期只读全局数据；渲染时与 View 显式数据合并（显式优先，产生新 map）。
	// Globals 为空时 data 原样透传；非空且 data 为 struct 时按导出字段转 map 合并。
	Globals map[string]any
	// Funcs 模板函数；与根包 WithViewFuncs 叠加，重名按配置错误处理。
	Funcs template.FuncMap
}

// Default 返回默认配置。
func Default() Config {
	return Config{
		Directory:       defaultDirectory,
		Suffix:          defaultSuffix,
		MaxTemplateSize: defaultMaxTemplateSize,
		MaxIncludeDepth: defaultMaxIncludeDepth,
		MaxExtendDepth:  defaultMaxExtendDepth,
	}
}

// normalize 补齐默认值并校验配置。
func (c Config) normalize() (Config, error) {
	if c.FS == nil && strings.TrimSpace(c.Directory) == "" {
		c.Directory = defaultDirectory
	}
	if c.Suffix == "" {
		c.Suffix = defaultSuffix
	}
	if c.MaxTemplateSize <= 0 {
		c.MaxTemplateSize = defaultMaxTemplateSize
	}
	if c.MaxIncludeDepth <= 0 {
		c.MaxIncludeDepth = defaultMaxIncludeDepth
	}
	if c.MaxExtendDepth <= 0 {
		c.MaxExtendDepth = defaultMaxExtendDepth
	}
	if len(c.Globals) > 0 {
		// 深冻结：对 map/slice/array 等容器递归复制，防止调用方后续修改嵌套值影响
		// 已构建的 Manager（v1.6.1，ADR-024）。指针/自定义结构按文档约定须只读。
		budget := 10000
		g := make(map[string]any, len(c.Globals))
		for k, v := range c.Globals {
			g[k] = cloneGlobalsValue(v, 64, &budget)
		}
		c.Globals = g
	}
	if !strings.HasPrefix(c.Suffix, ".") || strings.ContainsAny(c.Suffix, `/\`) {
		return Config{}, errConfigInvalid("模板后缀必须以 \".\" 开头且不能包含路径分隔符",
			errors.New("view: 非法 Suffix "+c.Suffix))
	}
	if c.MissingKey != MissingKeyEmpty && c.MissingKey != MissingKeyError {
		return Config{}, errConfigInvalid("MissingKey 取值非法",
			errors.New("view: MissingKey 只能是 MissingKeyEmpty 或 MissingKeyError"))
	}
	return c, nil
}

// openFS 返回实际读取的 FS，并确认根可用。
// FS 非 nil 时直接作为模板根（需要子目录时由调用方 fs.Sub）；否则用 Directory 建立磁盘 FS。
func (c Config) openFS() (fs.FS, error) {
	fsys := c.FS
	if fsys == nil {
		fsys = os.DirFS(c.Directory)
	}
	if _, err := fs.Stat(fsys, "."); err != nil {
		return nil, errConfigInvalid("模板目录/FS 不可用", err)
	}
	return fsys, nil
}

// cloneGlobalsValue 递归复制 Globals 中受支持的容器类型（map/slice/array/interface）。
// 深度或节点预算耗尽、或遇到指针/结构体/函数等类型时原样保留，由文档的
// “启动后只读” 契约约束（避免反射克隆任意对象与循环引用风险）。
func cloneGlobalsValue(v any, depth int, budget *int) any {
	if v == nil || depth <= 0 || *budget <= 0 {
		return v
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return v
		}
		*budget--
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			if *budget <= 0 {
				return v
			}
			val := cloneGlobalsValue(iter.Value().Interface(), depth-1, budget)
			valRV := reflect.ValueOf(val)
			if !valRV.IsValid() { // nil
				valRV = reflect.Zero(rv.Type().Elem())
			} else if !valRV.Type().AssignableTo(rv.Type().Elem()) {
				valRV = reflect.Zero(rv.Type().Elem())
			}
			out.SetMapIndex(iter.Key(), valRV)
		}
		return out.Interface()
	case reflect.Slice:
		if rv.IsNil() {
			return v
		}
		*budget--
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			if *budget <= 0 {
				return v
			}
			val := cloneGlobalsValue(rv.Index(i).Interface(), depth-1, budget)
			valRV := reflect.ValueOf(val)
			if !valRV.IsValid() {
				valRV = reflect.Zero(rv.Type().Elem())
			} else if !valRV.Type().AssignableTo(rv.Type().Elem()) {
				valRV = reflect.Zero(rv.Type().Elem())
			}
			out.Index(i).Set(valRV)
		}
		return out.Interface()
	case reflect.Array:
		*budget--
		out := reflect.New(rv.Type()).Elem()
		for i := 0; i < rv.Len(); i++ {
			if *budget <= 0 {
				return v
			}
			val := cloneGlobalsValue(rv.Index(i).Interface(), depth-1, budget)
			valRV := reflect.ValueOf(val)
			if !valRV.IsValid() {
				valRV = reflect.Zero(rv.Type().Elem())
			} else if !valRV.Type().AssignableTo(rv.Type().Elem()) {
				valRV = reflect.Zero(rv.Type().Elem())
			}
			out.Index(i).Set(valRV)
		}
		return out.Interface()
	default:
		return v
	}
}

var funcNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validateFuncs 校验函数名与值类型；签名合法性交给 html/template（构建期 recover）。
func validateFuncs(fm map[string]any) error {
	for name, fn := range fm {
		if !funcNameRe.MatchString(name) {
			return errFuncInvalid(name, "名称非法：只允许字母、数字、下划线且不以数字开头")
		}
		if strings.HasPrefix(name, internalPrefix) {
			return errFuncInvalid(name, "前缀 "+internalPrefix+" 由模板编译器保留")
		}
		if fn == nil {
			return errFuncInvalid(name, "不能为 nil")
		}
		if reflect.TypeOf(fn).Kind() != reflect.Func {
			return errFuncInvalid(name, "必须是函数")
		}
	}
	return nil
}

// asErr 归一化：已是 *errs.Error 原样返回，否则包成 config_invalid。
func asErr(err error, message string) *errs.Error {
	if err == nil {
		return nil
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return e
	}
	return errConfigInvalid(message, err)
}
