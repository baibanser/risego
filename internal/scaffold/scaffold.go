// Package scaffold 是 rise 生成器实现（总纲 §7.5/§12.2）：
// 只产出可编译、可运行的骨架；生成物带 Code generated 头；
// 模板版本与 CLI 版本绑定（.risego-version）。
package scaffold

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/internal/templates"
)

// Field CRUD 生成字段（模板渲染用；内部包不纳入 api-surface）。
type Field struct {
	Name              string // Go 字段名（CamelCase）
	Column            string // DB/JSON/Form 字段名
	GoType            string // string / int / int64 / bool / decimal.Decimal / time.Time / map[string]any
	ModelTag          string // `db:"..." json:"..." [default:"..."]`
	MigrationDef      string // schema 迁移链式调用
	CreateValidateTag string
	UpdateValidateTag string
	ValidSample       string // 生成测试的合法 Go 字面量
	InvalidSample     string // 生成测试的非法 Go 字面量
	Unique            bool   // 表级软删除部分唯一索引（deleted_at IS NULL）
	RefTable          string // 外键引用表名（ref=table.column）
	RefColumn         string // 外键引用列名
	BelongsTo         string // BelongsTo 关联字段/目标模型名（belongs=User）
	OnDelete          string // ON DELETE 动作（已归一化）
	OnUpdate          string // ON UPDATE 动作（已归一化）
}

// Relation 生成器的 BelongsTo 关联声明（模型字段 + Service 仓储选项）。
type Relation struct {
	FieldName  string // 模型关系字段名/目标类型（如 User）
	TargetType string // 目标模型类型（同 model 包，如 User）
	FKField    string // 本模型外键 Go 字段名（如 UserID）
	FKColumn   string // 本模型外键列名（如 user_id）
	RefTable   string // 目标表名
	RefColumn  string // 目标列名
}

// Data 模板渲染数据。
type Data struct {
	Module        string
	Version       string
	Name          string // User
	Table         string // user（snake_case 单数，D20）
	ModuleDir     string // api / admin
	Number        string // 迁移序号 0001
	Template      string // api / web / admin（rise new --template）
	IsWeb         bool   // web/admin：模板渲染 + 静态资源 + 首页
	IsAdmin       bool   // admin：额外 /admin 页面
	Fields        []Field
	Relations     []Relation
	HasValidation bool // 任一字段带校验规则（生成 validate_test 用）
}

func (d Data) hasGoType(typ string) bool {
	for _, f := range d.Fields {
		if f.GoType == typ {
			return true
		}
	}
	return false
}

// NeedDecimal 模板按需引入 decimal 包。
func (d Data) NeedDecimal() bool { return d.hasGoType("decimal.Decimal") }

// NeedTime 模板按需引入 time 包。
func (d Data) NeedTime() bool { return d.hasGoType("time.Time") }

// Starter 模板名（rise new --template；默认 api）。
const (
	TemplateAPI   = "api"
	TemplateWeb   = "web"
	TemplateAdmin = "admin"
)

var identRe = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)

// parseName 驼峰 → snake_case 单数（D20，与 TP parseName 一致）。
func parseName(name string) string {
	var sb strings.Builder
	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				sb.WriteByte('_')
			}
			sb.WriteRune(r + ('a' - 'A'))
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func validateStructName(name string) error {
	if !identRe.MatchString(name) {
		return errs.NewError("invalid_argument",
			fmt.Sprintf("名称 %q 必须为驼峰式大写开头（如 User、UserGroup）", name))
	}
	return nil
}

// render 渲染模板字符串。
func render(tmpl string, data Data) ([]byte, error) {
	t, err := template.New("t").Parse(tmpl)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "scaffold: 模板解析失败")
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, errs.Wrap(err, "internal_error", "scaffold: 模板渲染失败")
	}
	return buf.Bytes(), nil
}

// NewProject 生成 Starter 项目（总纲 §12.2 rise new）。
// templateName：api（默认）/ web / admin——web 与 admin 叠加 templates 渲染、
// 静态资源与首页；admin 额外生成 /admin 页面。
func NewProject(root, module, version, templateName string) error {
	if module == "" {
		return errs.NewError("invalid_argument", "rise new: 模块路径不能为空")
	}
	if templateName == "" {
		templateName = TemplateAPI
	}
	var overlays []string
	switch templateName {
	case TemplateAPI:
	case TemplateWeb:
		overlays = []string{"starter-web"}
	case TemplateAdmin:
		overlays = []string{"starter-web", "starter-admin"}
	default:
		return errs.NewError("invalid_argument",
			"rise new: 未知模板 "+templateName+"（可选 api / web / admin）")
	}
	if _, err := os.Stat(root); err == nil {
		entries, _ := os.ReadDir(root)
		if len(entries) > 0 {
			return errs.NewError("invalid_argument", "rise new: 目标目录非空: "+root)
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil { //nolint:gosec // 生成用户项目骨架目录需常规 0755 权限
		return errs.Wrap(err, "internal_error", "rise new: 创建目录失败")
	}
	data := Data{
		Module:   module,
		Version:  version,
		Template: templateName,
		IsWeb:    templateName != TemplateAPI,
		IsAdmin:  templateName == TemplateAdmin,
	}
	for _, sub := range append([]string{"starter"}, overlays...) {
		err := walkTemplates(sub, func(rel, content string) error {
			out, rerr := render(content, data)
			if rerr != nil {
				return rerr
			}
			target := filepath.Join(root, strings.TrimSuffix(rel, ".tmpl"))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // 生成用户项目源码目录需常规 0755 权限
				return errs.Wrap(err, "internal_error", "rise new: 创建目录失败")
			}
			return os.WriteFile(target, out, 0o644) //nolint:gosec // 生成用户项目源码文件需常规 0644 权限
		})
		if err != nil {
			return err
		}
	}
	if err := createPlaceholderDirs(root); err != nil {
		return err
	}
	fmt.Printf("已生成 %s（模块 %s，版本 %s，模板 %s）\n下一步：\n  cd %s\n  go mod tidy\n  go run . serve\n",
		root, module, version, templateName, root)
	return nil
}

// placeholderDirs 文档 02 §8 应用目录约定树中「暂无文件」的目录：
// 以 .gitkeep 占位入库，保证生成树完整（空目录 git 不追踪）。
var placeholderDirs = []string{
	"app/common/model", "app/common/service", "app/common/support",
	"app/api/controller", "app/api/service", "app/api/model", "app/api/validate",
	"app/admin/controller", "app/admin/service", "app/admin/model", "app/admin/validate",
	"database/seeders", "database/factories",
	"public", "view",
	"storage/app", "storage/logs",
	"tests",
}

// createPlaceholderDirs 创建约定占位目录（幂等）。
func createPlaceholderDirs(root string) error {
	for _, d := range placeholderDirs {
		p := filepath.Join(root, filepath.FromSlash(d))
		if err := os.MkdirAll(p, 0o755); err != nil { //nolint:gosec // 生成用户项目占位目录需常规 0755 权限
			return errs.Wrap(err, "internal_error", "rise new: 创建占位目录失败")
		}
		gitkeep := filepath.Join(p, ".gitkeep")
		if _, err := os.Stat(gitkeep); os.IsNotExist(err) {
			if err := os.WriteFile(gitkeep, []byte(""), 0o644); err != nil { //nolint:gosec // .gitkeep 为常规可读占位文件
				return errs.Wrap(err, "internal_error", "rise new: 写入 .gitkeep 失败")
			}
		}
	}
	return nil
}

// walkTemplates 遍历内嵌子树（rel 为子树内相对路径）。
func walkTemplates(root string, fn func(rel, content string) error) error {
	return fs.WalkDir(templates.FS, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := templates.FS.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, root+"/")
		return fn(rel, string(raw))
	})
}

// templatesRead 从内嵌 FS 读取模板。
func templatesRead(name string) (string, error) {
	raw, err := templates.FS.ReadFile(name)
	if err != nil {
		return "", errs.Wrap(err, "internal_error", "rise: 读取模板失败")
	}
	return string(raw), nil
}

// defaultCRUDFieldSpecs 默认 CRUD 字段（与旧模板兼容：username/email/status）。
func defaultCRUDFieldSpecs() []string {
	return []string{"username:string:32:min=3:unique", "email:string:128", "status:int:default=1"}
}

var (
	fieldColumnRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	fieldGoNameRe = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	fieldRefRe    = regexp.MustCompile(`^([a-z][a-z0-9_]*)\.([a-z][a-z0-9_]*)$`)
	defaultValRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

var fkAllowedTypes = map[string]bool{"int": true, "bigint": true, "uuid": true, "string": true}

var fkActionMap = map[string]string{
	"cascade":     "CASCADE",
	"restrict":    "RESTRICT",
	"set_null":    "SET NULL",
	"set_default": "SET DEFAULT",
	"no_action":   "NO ACTION",
}

func parseFKAction(param, raw string) (string, error) {
	key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(raw)), " ", "_")
	action, ok := fkActionMap[key]
	if !ok {
		return "", fieldErr("--field %s 动作 %q 不支持（可选 cascade/restrict/set_null/set_default/no_action）", param, raw)
	}
	return action, nil
}

var reservedRelationFields = map[string]bool{
	"ID": true, "CreatedAt": true, "UpdatedAt": true, "DeletedAt": true, "TableName": true,
}

func toGoFieldName(col string) string {
	var sb strings.Builder
	for _, part := range strings.Split(col, "_") {
		if part == "" {
			continue
		}
		if part == "id" {
			sb.WriteString("ID")
			continue
		}
		if part == "uuid" {
			sb.WriteString("UUID")
			continue
		}
		sb.WriteString(strings.ToUpper(part[:1]))
		sb.WriteString(part[1:])
	}
	return sb.String()
}

func fieldErr(format string, args ...any) error {
	return errs.NewError("invalid_argument", fmt.Sprintf(format, args...))
}

// parseFields 解析 --field 规格（可多值/逗号分隔）；缺省使用默认字段。
func parseFields(specs []string) ([]Field, error) {
	var items []string
	for _, spec := range specs {
		for _, part := range strings.Split(spec, ",") {
			if p := strings.TrimSpace(part); p != "" {
				items = append(items, p)
			}
		}
	}
	if len(items) == 0 {
		items = defaultCRUDFieldSpecs()
	}
	reserved := map[string]bool{"id": true, "created_at": true, "updated_at": true, "deleted_at": true}
	seen := map[string]bool{}
	fields := make([]Field, 0, len(items))
	for _, item := range items {
		f, err := parseFieldSpec(item)
		if err != nil {
			return nil, err
		}
		if reserved[f.Column] {
			return nil, fieldErr("--field 字段名 %q 为保留列（id/created_at/updated_at/deleted_at）", f.Column)
		}
		if seen[f.Column] {
			return nil, fieldErr("--field 字段 %q 重复", f.Column)
		}
		seen[f.Column] = true
		fields = append(fields, f)
	}
	return fields, nil
}

// parseFieldSpec 解析单字段：name:type[:size][:min=N][:default=V][:unique][:ref=table.col][:belongs=Struct][:ondelete=Action][:onupdate=Action]。
func parseFieldSpec(spec string) (Field, error) {
	parts := strings.Split(spec, ":")
	if len(parts) < 2 {
		return Field{}, fieldErr("--field 规格 %q 非法（应为 name:type[:size][:min=N][:default=V][:unique]）", spec)
	}
	col := strings.TrimSpace(parts[0])
	typ := strings.ToLower(strings.TrimSpace(parts[1]))
	if !fieldColumnRe.MatchString(col) {
		return Field{}, fieldErr("--field 字段名 %q 非法（小写字母开头，仅 a-z0-9_）", col)
	}
	name := toGoFieldName(col)
	if !fieldGoNameRe.MatchString(name) {
		return Field{}, fieldErr("--field 字段名 %q 无法生成合法 Go 字段名", col)
	}
	switch typ {
	case "string", "text", "int", "bigint", "bool", "decimal", "uuid", "time", "jsonb":
	default:
		return Field{}, fieldErr("--field 类型 %q 不支持（可选 string/text/int/bigint/bool/decimal/uuid/time/jsonb）", typ)
	}
	size, minLen := 0, 0
	precision, scale := 0, 0
	scaleSet := false
	defaultVal := ""
	hasDefault, unique := false, false
	refTable, refColumn, belongs, onDelete, onUpdate := "", "", "", "", ""
	refSet, belongsSet, onDeleteSet, onUpdateSet := false, false, false, false
	for _, raw := range parts[2:] {
		p := strings.TrimSpace(raw)
		if p == "" {
			return Field{}, fieldErr("--field 规格 %q 含空参数", spec)
		}
		switch {
		case p == "unique":
			unique = true
		case strings.HasPrefix(p, "min="):
			if typ != "string" && typ != "text" {
				return Field{}, fieldErr("--field 字段 %q 类型 %s 不支持 min", col, typ)
			}
			n, err := strconv.Atoi(strings.TrimPrefix(p, "min="))
			if err != nil || n < 0 {
				return Field{}, fieldErr("--field 字段 %q 的 min 参数非法: %q", col, p)
			}
			minLen = n
		case strings.HasPrefix(p, "default="):
			if hasDefault {
				return Field{}, fieldErr("--field 字段 %q 重复声明 default", col)
			}
			v := strings.TrimPrefix(p, "default=")
			if !defaultValRe.MatchString(v) || strings.Contains(v, "--") {
				return Field{}, fieldErr("--field 字段 %q 的 default 值非法: %q", col, v)
			}
			defaultVal = v
			hasDefault = true
		case strings.HasPrefix(p, "ref="):
			if refSet {
				return Field{}, fieldErr("--field 字段 %q 重复声明 ref", col)
			}
			v := strings.TrimPrefix(p, "ref=")
			m := fieldRefRe.FindStringSubmatch(v)
			if m == nil {
				return Field{}, fieldErr("--field 字段 %q 的 ref 规格 %q 非法（应为 table.column）", col, v)
			}
			if !fkAllowedTypes[typ] {
				return Field{}, fieldErr("--field 字段 %q 类型 %s 不支持 ref 外键（仅 int/bigint/uuid/string）", col, typ)
			}
			refTable, refColumn = m[1], m[2]
			refSet = true
		case strings.HasPrefix(p, "belongs="):
			if belongsSet {
				return Field{}, fieldErr("--field 字段 %q 重复声明 belongs", col)
			}
			v := strings.TrimPrefix(p, "belongs=")
			if !fieldGoNameRe.MatchString(v) {
				return Field{}, fieldErr("--field 字段 %q 的 belongs 目标模型名 %q 非法（应为导出 Go 标识符）", col, v)
			}
			belongs = v
			belongsSet = true
		case strings.HasPrefix(p, "ondelete="):
			if onDeleteSet {
				return Field{}, fieldErr("--field 字段 %q 重复声明 ondelete", col)
			}
			action, err := parseFKAction("ondelete", strings.TrimPrefix(p, "ondelete="))
			if err != nil {
				return Field{}, err
			}
			onDelete = action
			onDeleteSet = true
		case strings.HasPrefix(p, "onupdate="):
			if onUpdateSet {
				return Field{}, fieldErr("--field 字段 %q 重复声明 onupdate", col)
			}
			action, err := parseFKAction("onupdate", strings.TrimPrefix(p, "onupdate="))
			if err != nil {
				return Field{}, err
			}
			onUpdate = action
			onUpdateSet = true
		default:
			n, err := strconv.Atoi(p)
			if err != nil {
				return Field{}, fieldErr("--field 字段 %q 含未知参数 %q", col, p)
			}
			switch typ {
			case "string":
				if size != 0 || n <= 0 || n > 65535 {
					return Field{}, fieldErr("--field 字段 %q 长度参数非法: %q", col, p)
				}
				size = n
			case "decimal":
				if precision == 0 {
					if n < 1 || n > 1000 {
						return Field{}, fieldErr("--field 字段 %q 的 decimal precision 非法（1..1000）: %q", col, p)
					}
					precision = n
				} else if !scaleSet {
					if n < 0 || n > precision {
						return Field{}, fieldErr("--field 字段 %q 的 decimal scale 非法（0..precision）: %q", col, p)
					}
					scale = n
					scaleSet = true
				} else {
					return Field{}, fieldErr("--field 字段 %q 的 decimal 仅支持 precision/scale 两个数值参数", col)
				}
			default:
				return Field{}, fieldErr("--field 字段 %q 类型 %s 不支持长度参数", col, typ)
			}
		}
	}
	if belongsSet && !refSet {
		return Field{}, fieldErr("--field 字段 %q 的 belongs 需要同时声明 ref=table.column", col)
	}
	if (onDeleteSet || onUpdateSet) && !refSet {
		return Field{}, fieldErr("--field 字段 %q 的 ondelete/onupdate 需要同时声明 ref=table.column", col)
	}
	if typ == "decimal" {
		if precision == 0 {
			precision = 20
		}
		if !scaleSet {
			scale = 2
		}
		if scale > precision {
			return Field{}, fieldErr("--field 字段 %q 的 decimal scale=%d 大于 precision=%d", col, scale, precision)
		}
	}

	chain := func(base string) string {
		if hasDefault {
			base += fmt.Sprintf(".Default(%q)", defaultVal)
		}
		return base
	}
	f := Field{Column: col, Name: name}
	switch typ {
	case "string":
		if size == 0 {
			size = 255
		}
		if minLen > size {
			return Field{}, fieldErr("--field 字段 %q 的 min=%d 大于长度 %d", col, minLen, size)
		}
		f.GoType = "string"
		f.MigrationDef = chain(fmt.Sprintf(`t.String(%q, %d)`, col, size))
		if col == "email" {
			if hasDefault {
				f.CreateValidateTag = "omitempty,email"
			} else {
				f.CreateValidateTag = "required,email"
			}
			f.UpdateValidateTag = "omitempty,email"
			f.ValidSample = `"a@b.com"`
			f.InvalidSample = `"not-an-email"`
		} else {
			if hasDefault {
				f.CreateValidateTag = "omitempty"
			} else {
				f.CreateValidateTag = "required"
			}
			if minLen > 0 {
				f.CreateValidateTag += fmt.Sprintf(",min=%d", minLen)
			}
			f.CreateValidateTag += fmt.Sprintf(",max=%d", size)
			f.UpdateValidateTag = "omitempty"
			if minLen > 0 {
				f.UpdateValidateTag += fmt.Sprintf(",min=%d", minLen)
			}
			f.UpdateValidateTag += fmt.Sprintf(",max=%d", size)
			validLen := minLen
			if validLen < 1 {
				validLen = 1
			}
			if validLen > size {
				validLen = size
			}
			f.ValidSample = strconv.Quote(strings.Repeat("a", validLen))
			switch {
			case minLen > 1:
				f.InvalidSample = strconv.Quote(strings.Repeat("a", minLen-1))
			case minLen == 1:
				f.InvalidSample = `""`
			case hasDefault:
				f.InvalidSample = strconv.Quote(strings.Repeat("a", size+1))
			default:
				f.InvalidSample = `""`
			}
		}
	case "text":
		f.GoType = "string"
		f.MigrationDef = chain(fmt.Sprintf(`t.Text(%q)`, col))
		if hasDefault {
			f.CreateValidateTag = "omitempty"
		} else {
			f.CreateValidateTag = "required"
		}
		if minLen > 0 {
			f.CreateValidateTag += fmt.Sprintf(",min=%d", minLen)
		}
		f.UpdateValidateTag = "omitempty"
		if minLen > 0 {
			f.UpdateValidateTag += fmt.Sprintf(",min=%d", minLen)
		}
		f.ValidSample = `"sample"`
		if minLen > 0 {
			f.ValidSample = strconv.Quote(strings.Repeat("a", minLen))
		}
		if minLen > 1 {
			f.InvalidSample = strconv.Quote(strings.Repeat("a", minLen-1))
		} else {
			f.InvalidSample = `""`
		}
	case "int":
		f.GoType = "int"
		f.MigrationDef = chain(fmt.Sprintf(`t.Integer(%q)`, col))
		f.ValidSample, f.InvalidSample = "1", "1"
		if refSet {
			if hasDefault {
				f.CreateValidateTag = "omitempty"
			} else {
				f.CreateValidateTag = "required"
			}
			f.UpdateValidateTag = "omitempty"
			f.InvalidSample = "0"
		}
	case "bigint":
		f.GoType = "int64"
		f.MigrationDef = chain(fmt.Sprintf(`t.BigInteger(%q)`, col))
		f.ValidSample, f.InvalidSample = "1", "1"
		if refSet {
			if hasDefault {
				f.CreateValidateTag = "omitempty"
			} else {
				f.CreateValidateTag = "required"
			}
			f.UpdateValidateTag = "omitempty"
			f.InvalidSample = "0"
		}
	case "bool":
		f.GoType = "bool"
		f.MigrationDef = chain(fmt.Sprintf(`t.Boolean(%q)`, col))
		f.ValidSample, f.InvalidSample = "true", "true"
	case "decimal":
		f.GoType = "decimal.Decimal"
		f.MigrationDef = chain(fmt.Sprintf(`t.Decimal(%q, %d, %d)`, col, precision, scale))
		if hasDefault {
			f.CreateValidateTag = "omitempty"
		} else {
			f.CreateValidateTag = "required"
		}
		f.UpdateValidateTag = "omitempty"
		f.ValidSample = `decimal.RequireFromString("12.34")`
		f.InvalidSample = `decimal.Decimal{}`
	case "uuid":
		f.GoType = "string"
		f.MigrationDef = chain(fmt.Sprintf(`t.UUID(%q)`, col))
		if hasDefault {
			f.CreateValidateTag = "omitempty,uuid"
		} else {
			f.CreateValidateTag = "required,uuid"
		}
		f.UpdateValidateTag = "omitempty,uuid"
		f.ValidSample = `"550e8400-e29b-41d4-a716-446655440000"`
		f.InvalidSample = `"not-a-uuid"`
	case "time":
		f.GoType = "time.Time"
		f.MigrationDef = chain(fmt.Sprintf(`t.TimestampTZ(%q)`, col))
		if hasDefault {
			f.CreateValidateTag = "omitempty"
		} else {
			f.CreateValidateTag = "required"
		}
		f.UpdateValidateTag = "omitempty"
		f.ValidSample = `time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)`
		f.InvalidSample = `time.Time{}`
	case "jsonb":
		f.GoType = "map[string]any"
		f.MigrationDef = chain(fmt.Sprintf(`t.JSONB(%q)`, col))
		if hasDefault {
			f.CreateValidateTag = "omitempty"
		} else {
			f.CreateValidateTag = "required"
		}
		f.UpdateValidateTag = "omitempty"
		f.ValidSample = `map[string]any{"key": "value"}`
		f.InvalidSample = `nil`
	}
	f.Unique = unique
	f.RefTable = refTable
	f.RefColumn = refColumn
	f.BelongsTo = belongs
	f.OnDelete = onDelete
	f.OnUpdate = onUpdate
	f.ModelTag = fmt.Sprintf(`db:"%s" json:"%s"`, col, col)
	if hasDefault {
		f.ModelTag += fmt.Sprintf(` default:"%s"`, defaultVal)
	}
	return f, nil
}

// buildRelations 为带 belongs 的外键字段生成 BelongsTo 关联声明并校验命名冲突。
func buildRelations(fields []Field) ([]Relation, error) {
	fieldNames := make(map[string]bool, len(fields))
	for _, f := range fields {
		fieldNames[f.Name] = true
	}
	seen := make(map[string]bool)
	var rels []Relation
	for _, f := range fields {
		if f.BelongsTo == "" {
			continue
		}
		if f.RefTable == "" || f.RefColumn == "" {
			return nil, fieldErr("--field 字段 %q 的 belongs 需要同时声明 ref=table.column", f.Column)
		}
		if reservedRelationFields[f.BelongsTo] || fieldNames[f.BelongsTo] || seen[f.BelongsTo] {
			return nil, fieldErr("--field 字段 %q 的关联字段名 %q 与模型字段/保留字段/其他关系冲突", f.Column, f.BelongsTo)
		}
		seen[f.BelongsTo] = true
		rels = append(rels, Relation{
			FieldName:  f.BelongsTo,
			TargetType: f.BelongsTo,
			FKField:    f.Name,
			FKColumn:   f.Column,
			RefTable:   f.RefTable,
			RefColumn:  f.RefColumn,
		})
	}
	return rels, nil
}

// MakeCRUD 一次生成 controller/service/model/validate/migration/测试（总纲 §12.2）。
func MakeCRUD(root, module, moduleDir, name string, fieldSpecs ...string) error {
	if err := validateStructName(name); err != nil {
		return err
	}
	fields, err := parseFields(fieldSpecs)
	if err != nil {
		return err
	}
	relations, err := buildRelations(fields)
	if err != nil {
		return err
	}
	if moduleDir == "" {
		moduleDir = "api"
	}
	data := Data{
		Module:    module,
		Name:      name,
		Table:     parseName(name),
		ModuleDir: moduleDir,
		Fields:    fields,
		Relations: relations,
	}
	for _, f := range fields {
		if f.CreateValidateTag != "" {
			data.HasValidation = true
		}
	}
	num, err := NextMigrationNumber(filepath.Join(root, "database", "migrations"))
	if err != nil {
		return err
	}
	data.Number = num
	targets := []struct {
		tmpl string
		rel  string
	}{
		{"crud/model.go.tmpl", fmt.Sprintf("app/%s/model/%s.go", moduleDir, data.Table)},
		{"crud/validate.go.tmpl", fmt.Sprintf("app/%s/validate/%s.go", moduleDir, data.Table)},
		{"crud/validate_test.go.tmpl", fmt.Sprintf("app/%s/validate/%s_test.go", moduleDir, data.Table)},
		{"crud/service.go.tmpl", fmt.Sprintf("app/%s/service/%s.go", moduleDir, data.Table)},
		{"crud/controller.go.tmpl", fmt.Sprintf("app/%s/controller/%s.go", moduleDir, data.Table)},
		{"crud/migration.go.tmpl", fmt.Sprintf("database/migrations/%s_create_%s.go", num, data.Table)},
		{"crud/routes.go.tmpl", fmt.Sprintf("routes/%s.go", data.Table)},
	}
	for _, t := range targets {
		content, err := templatesRead(t.tmpl)
		if err != nil {
			return err
		}
		out, err := render(content, data)
		if err != nil {
			return err
		}
		target := filepath.Join(root, t.rel)
		if _, err := os.Stat(target); err == nil {
			return errs.NewError("conflict", "rise: 文件已存在，拒绝覆盖: "+t.rel)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // 生成用户项目源码目录需常规 0755 权限
			return errs.Wrap(err, "internal_error", "rise: 创建目录失败")
		}
		if err := os.WriteFile(target, out, 0o644); err != nil { //nolint:gosec // 生成用户项目源码文件需常规 0644 权限
			return errs.Wrap(err, "internal_error", "rise: 写入失败")
		}
	}
	fmt.Printf("已生成 %s CRUD（migration %s_create_%s）；在 bootstrap 中接线 routes.Register%sRoutes\n",
		name, num, data.Table, name)
	return nil
}

// MakeMigration 生成迁移骨架（Up/Down，文档 04 §8）。
func MakeMigration(root, name string) (string, error) {
	if name == "" || strings.ContainsAny(name, " /\\") {
		return "", errs.NewError("invalid_argument", "rise: 迁移名称非法")
	}
	num, err := NextMigrationNumber(filepath.Join(root, "database", "migrations"))
	if err != nil {
		return "", err
	}
	data := Data{Number: num, Name: name}
	tmpl := `// Code generated by rise. DO NOT EDIT.
// 破坏性操作请在文件名追加 _destructive（执行需 --allow-destructive，文档 04 §8.4）。
// Down 无法无损还原时实现 Irreversible() bool 返回 true。

package migrations

import "github.com/baibanser/risego/schema"

// Migration{{.Number}}_{{.Name}} {{.Name}}
type Migration{{.Number}}_{{.Name}} struct{}

func (Migration{{.Number}}_{{.Name}}) Name() string { return "{{.Number}}_{{.Name}}" }

func (Migration{{.Number}}_{{.Name}}) Up(b *schema.Builder) error {
	// b.Create("table", func(t *schema.Table) { ... })
	return nil
}

func (Migration{{.Number}}_{{.Name}}) Down(b *schema.Builder) error {
	// b.DropTable("table")
	return nil
}
`
	out, err := render(tmpl, data)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "database", "migrations")
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // 生成用户项目 migrations 目录需常规 0755 权限
		return "", errs.Wrap(err, "internal_error", "rise: 创建目录失败")
	}
	target := filepath.Join(dir, fmt.Sprintf("%s_%s.go", num, name))
	if err := os.WriteFile(target, out, 0o644); err != nil { //nolint:gosec // 生成用户项目迁移文件需常规 0644 权限
		return "", errs.Wrap(err, "internal_error", "rise: 写入失败")
	}
	return target, nil
}

// MakeSimple 生成单项骨架（make:model/service/controller/validate 复用 crud 模板）。
func MakeSimple(root, module, moduleDir, name, tmpl string) error {
	if err := validateStructName(name); err != nil {
		return err
	}
	if moduleDir == "" {
		moduleDir = "api"
	}
	fields, err := parseFields(nil)
	if err != nil {
		return err
	}
	data := Data{Module: module, Name: name, Table: parseName(name), ModuleDir: moduleDir, Fields: fields}
	for _, f := range fields {
		if f.CreateValidateTag != "" {
			data.HasValidation = true
		}
	}
	content, err := templatesRead(tmpl)
	if err != nil {
		return err
	}
	rel := tmplRelPath(tmpl, data.Table)
	target := filepath.Join(root, rel)
	if _, err := os.Stat(target); err == nil {
		return errs.NewError("conflict", "rise: 文件已存在，拒绝覆盖: "+rel)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // 生成用户项目源码目录需常规 0755 权限
		return errs.Wrap(err, "internal_error", "rise: 创建目录失败")
	}
	out, err := render(content, data)
	if err != nil {
		return err
	}
	if err := os.WriteFile(target, out, 0o644); err != nil { //nolint:gosec // 生成用户项目源码文件需常规 0644 权限
		return errs.Wrap(err, "internal_error", "rise: 写入失败")
	}
	fmt.Println("已生成", target)
	return nil
}

// tmplRelPath 模板 → 项目内相对路径。
func tmplRelPath(tmpl, table string) string {
	switch tmpl {
	case "crud/model.go.tmpl":
		return fmt.Sprintf("app/api/model/%s.go", table)
	case "crud/service.go.tmpl":
		return fmt.Sprintf("app/api/service/%s.go", table)
	case "crud/controller.go.tmpl":
		return fmt.Sprintf("app/api/controller/%s.go", table)
	case "crud/validate.go.tmpl":
		return fmt.Sprintf("app/api/validate/%s.go", table)
	}
	return ""
}

// NextMigrationNumber 计算下一个迁移序号（0001 起）。
func NextMigrationNumber(dir string) (string, error) {
	max := 0
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "0001", nil
		}
		return "", errs.Wrap(err, "internal_error", "rise: 读取迁移目录失败")
	}
	re := regexp.MustCompile(`^(\d{4})_`)
	for _, e := range entries {
		if m := re.FindStringSubmatch(e.Name()); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n > max {
				max = n
			}
		}
	}
	return fmt.Sprintf("%04d", max+1), nil
}

// SortStrings 供内部排序。
func SortStrings(s []string) { sort.Strings(s) }
