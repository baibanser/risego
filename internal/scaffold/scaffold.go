// Package scaffold 是 rise 生成器实现（总纲 §7.5/§12.2）：
// 只产出可编译、可运行的骨架；生成物带 Code generated 头；
// 模板版本与 CLI 版本绑定（.risego-version）。
package scaffold

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/templates"
)

// Field CRUD 生成字段（模板渲染用；内部包不纳入 api-surface）。
type Field struct {
	Name                string // Go 字段名（CamelCase）
	Column              string // DB/JSON/Form 字段名
	GoType              string // string / int / int64 / bool / decimal.Decimal / time.Time / map[string]any
	ModelTag            string // `db:"..." json:"..." [default:"..."]`
	MigrationDef        string // schema 迁移链式调用
	CreateValidateTag   string
	UpdateValidateTag   string
	ValidSample         string // 生成测试的合法 Go 字面量
	InvalidSample       string // 生成测试的非法 Go 字面量
	UpdateInvalidSample string // 生成 Update 请求测试的非法 Go 字面量（omitempty 下确实触发规则）
	Unique              bool   // 表级软删除部分唯一索引（deleted_at IS NULL）
	RefTable            string // 外键引用表名（ref=table.column）
	RefColumn           string // 外键引用列名
	BelongsTo           string // BelongsTo 关联字段/目标模型名（belongs=User）
	OnDelete            string // ON DELETE 动作（已归一化）
	OnUpdate            string // ON UPDATE 动作（已归一化）
	Updatable           bool   // 是否允许进入 CRUD PUT/PATCH 更新 DTO/字段白名单
	Nullable            bool   // 列是否可空（:nullable；仅影响迁移 .Nullable() 与 PATCH null 策略）
	Sensitive           bool   // 凭据秘密列：不得进入响应 DTO 字段/赋值
}

// Relation 生成器的 BelongsTo 关联声明（模型字段 + Service 仓储选项）。
type Relation struct {
	FieldName  string // 模型关系字段名/目标类型（如 User）
	TargetType string // 目标模型类型（同 model 包，如 User）
	FKField    string // 本模型外键 Go 字段名（如 UserID）
	FKColumn   string // 本模型外键列名（如 user_id）
	RefTable   string // 目标表名
	RefColumn  string // 目标列名
	TargetTP51 bool   // 目标生成仓储使用 WithTP51Timestamps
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
	HasValidation bool   // 任一字段带校验规则（生成 validate_test 用）
	UUIDPK        bool   // 主键为 UUID（orm.UUIDModel + WithUUIDPK + schema.UUID/gen_random_uuid）
	AuthNone      bool   // --auth=none：路由不接收认证包装并带 //rise:auth=none 标记（仅本地原型）
	Timestamps    string // "laravel"（默认 created_at/updated_at/deleted_at）/ "tp51"（create_time/update_time/delete_time）
	CommandName   string // make:command/make:middleware 派生的 Go 导出名
	CommandUse    string // make:command 命令 Use / make:middleware 展示名
}

// CRUDOptions 生成器可选行为（默认 int64 主键、auth=required、laravel 时间戳）。
type CRUDOptions struct {
	UUIDPK     bool   // --uuid：UUID 主键
	AuthNone   bool   // --auth=none：路由不接入认证包装并带 //rise:auth=none 标记（仅本地原型）
	Timestamps string // --timestamps：""/"laravel" 默认列名；"tp51" 生成 create_time/update_time/delete_time
}

func (d Data) hasGoType(typ string) bool {
	for _, f := range d.Fields {
		if f.GoType == typ {
			return true
		}
	}
	return false
}

// IDType 主键 Go 类型：UUID 主键为 string，默认 int64。
func (d Data) IDType() string {
	if d.UUIDPK {
		return "string"
	}
	return "int64"
}

// IDLiteral 生成测试用主键示例字面量。
func (d Data) IDLiteral() string {
	if d.UUIDPK {
		return `"00000000-0000-0000-0000-000000000001"`
	}
	return "123"
}

// TP51Timestamps 是否使用 TP5.1 时间/软删除列名（--timestamps=tp51）。
func (d Data) TP51Timestamps() bool { return d.Timestamps == "tp51" }

// SoftDeleteColumn 软删除列名（tp51 为 delete_time，默认 deleted_at）。
func (d Data) SoftDeleteColumn() string {
	if d.TP51Timestamps() {
		return "delete_time"
	}
	return "deleted_at"
}

// NeedDecimal 模板按需引入 decimal 包。
func (d Data) NeedDecimal() bool { return d.hasGoType("decimal.Decimal") }

// NeedTime 模板按需引入 time 包。
func (d Data) NeedTime() bool { return d.hasGoType("time.Time") }

// HasUpdatable 是否存在可进入 PUT 更新的字段。
func (d Data) HasUpdatable() bool {
	for _, f := range d.Fields {
		if f.Updatable {
			return true
		}
	}
	return false
}

// UpdateInvalidField 返回首个可构造非法 Update 请求的可更新字段，供生成 Update 请求验证测试。
func (d Data) UpdateInvalidField() *Field {
	for i := range d.Fields {
		if d.Fields[i].Updatable && d.Fields[i].UpdateInvalidSample != "" {
			return &d.Fields[i]
		}
	}
	return nil
}

// FirstUpdatableField 返回首个可更新字段，供生成 PATCH 三态测试使用。
func (d Data) FirstUpdatableField() *Field {
	for i := range d.Fields {
		if d.Fields[i].Updatable {
			return &d.Fields[i]
		}
	}
	return nil
}

// ResponseFields 返回可进入响应 DTO 的字段（排除凭据秘密列）。
func (d Data) ResponseFields() []Field {
	out := make([]Field, 0, len(d.Fields))
	for _, f := range d.Fields {
		if !f.Sensitive {
			out = append(out, f)
		}
	}
	return out
}

// Starter 模板名（rise new --template；默认 minimal）。
const (
	TemplateMinimal = "minimal"
	TemplateAPI     = "api"
	TemplateWeb     = "web"
	TemplateAdmin   = "admin"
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

var moduleDirRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// normalizeModuleDir 校验 --dir 模块标识符；空值沿用默认 api。
func normalizeModuleDir(dir string) (string, error) {
	if dir == "" {
		dir = "api"
	}
	if !moduleDirRe.MatchString(dir) {
		return "", errs.NewError("invalid_argument",
			fmt.Sprintf("--dir 模块目录 %q 非法：需以小写字母开头，仅允许 a-z、0-9 和下划线（如 api、admin、actor）", dir))
	}
	return dir, nil
}

// safeProjectPath 将项目内相对路径安全解析为目标绝对路径，拒绝越出项目根目录。
func safeProjectPath(root, rel string) (string, error) {
	cleanRel := filepath.ToSlash(filepath.Clean(rel))
	if cleanRel == "." || cleanRel == "" || filepath.IsAbs(rel) || strings.HasPrefix(cleanRel, "../") || cleanRel == ".." {
		return "", errs.NewError("invalid_argument", "rise: 生成目标路径非法: "+rel)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", errs.Wrap(err, "internal_error", "rise: 解析项目根目录失败")
	}
	target := filepath.Join(absRoot, filepath.FromSlash(cleanRel))
	relToRoot, err := filepath.Rel(absRoot, target)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
		return "", errs.NewError("invalid_argument", "rise: 生成目标越出项目根目录: "+rel)
	}
	return target, nil
}

// genFile 是一次生成事务中的单个目标文件。
type genFile struct {
	rel string
	out []byte
}

// writeGeneratedFiles 先完成全部目标路径冲突预检，再独占创建写入；任一步失败回滚本次已写入文件。
func writeGeneratedFiles(root string, files []genFile) error {
	if len(files) == 0 {
		return errs.NewError("invalid_argument", "rise: 没有可生成的模板目标")
	}
	type prepared struct {
		rel    string
		target string
		out    []byte
	}
	plan := make([]prepared, 0, len(files))
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		target, err := safeProjectPath(root, f.rel)
		if err != nil {
			return err
		}
		cleanRel := filepath.ToSlash(filepath.Clean(f.rel))
		if seen[cleanRel] {
			return errs.NewError("invalid_argument", "rise: 生成目标重复: "+cleanRel)
		}
		seen[cleanRel] = true
		if _, err := os.Stat(target); err == nil {
			return errs.NewError("conflict", "rise: 文件已存在，拒绝覆盖: "+cleanRel)
		} else if !os.IsNotExist(err) {
			return errs.Wrap(err, "internal_error", "rise: 检查目标文件失败: "+cleanRel)
		}
		plan = append(plan, prepared{rel: cleanRel, target: target, out: f.out})
	}
	var createdDirs []string
	var written []string
	rollback := func() {
		for i := len(written) - 1; i >= 0; i-- {
			_ = os.Remove(written[i])
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = os.Remove(createdDirs[i])
		}
	}
	for _, p := range plan {
		dir := filepath.Dir(p.target)
		var missing []string
		for cur := dir; ; cur = filepath.Dir(cur) {
			if _, err := os.Stat(cur); err == nil {
				break
			} else if !os.IsNotExist(err) {
				rollback()
				return errs.Wrap(err, "internal_error", "rise: 检查目标目录失败")
			}
			missing = append(missing, cur)
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
		}
		if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // 生成用户项目源码目录需常规 0755 权限
			rollback()
			return errs.Wrap(err, "internal_error", "rise: 创建目录失败")
		}
		for i := len(missing) - 1; i >= 0; i-- {
			createdDirs = append(createdDirs, missing[i])
		}
		f, err := os.OpenFile(p.target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // 生成用户项目源码文件需常规 0644 权限
		if err != nil {
			rollback()
			if os.IsExist(err) {
				return errs.NewError("conflict", "rise: 文件已存在，拒绝覆盖: "+p.rel)
			}
			return errs.Wrap(err, "internal_error", "rise: 写入失败: "+p.rel)
		}
		_, werr := f.Write(p.out)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			rollback()
			if werr != nil {
				return errs.Wrap(werr, "internal_error", "rise: 写入失败: "+p.rel)
			}
			return errs.Wrap(cerr, "internal_error", "rise: 写入失败: "+p.rel)
		}
		written = append(written, p.target)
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

// normalizeTemplate 归一化 Starter 模板名并校验（空值默认 minimal）。
func normalizeTemplate(templateName string) (string, error) {
	if templateName == "" {
		return TemplateMinimal, nil
	}
	switch templateName {
	case TemplateMinimal, TemplateAPI, TemplateWeb, TemplateAdmin:
		return templateName, nil
	default:
		return "", errs.NewError("invalid_argument",
			"rise new: 未知模板 "+templateName+"（可选 minimal / api / web / admin）")
	}
}

// templateOverlays 返回模板叠加层（按顺序覆盖基础 starter 文件）。
func templateOverlays(templateName string) []string {
	switch templateName {
	case TemplateMinimal:
		return []string{"starter-minimal"}
	case TemplateWeb:
		return []string{"starter-web"}
	case TemplateAdmin:
		return []string{"starter-web", "starter-admin"}
	default:
		return nil
	}
}

// minimalOmittedConfigs minimal 模板不生成/不加载的配置模板（RG20-011，ADR-087）。
// minimal bootstrap 只读取 config/database.yaml；其余设施属于 api/web/admin 进阶层，
// 避免生成未被读取的配置文件误导新项目。
var minimalOmittedConfigs = []string{
	"config/app.yaml",
	"config/auth.yaml",
	"config/cache.yaml",
	"config/log.yaml",
	"config/queue.yaml",
	"config/session.yaml",
}

func isMinimalOmittedConfig(rel string) bool {
	for _, omitted := range minimalOmittedConfigs {
		if rel == omitted {
			return true
		}
	}
	return false
}

// renderProjectFiles 在内存中渲染指定 Starter 模板的全部文件（按相对路径排序）。
// 供 NewProject 落盘与测试直接校验文件集/配置/依赖闭包（不写磁盘）。
func renderProjectFiles(module, version, templateName string) ([]genFile, error) {
	if module == "" {
		return nil, errs.NewError("invalid_argument", "rise new: 模块路径不能为空")
	}
	tpl, err := normalizeTemplate(templateName)
	if err != nil {
		return nil, err
	}
	data := Data{
		Module:   module,
		Version:  version,
		Template: tpl,
		IsWeb:    tpl == TemplateWeb || tpl == TemplateAdmin,
		IsAdmin:  tpl == TemplateAdmin,
	}
	filesByRel := make(map[string][]byte)
	for _, sub := range append([]string{"starter"}, templateOverlays(tpl)...) {
		if err := walkTemplates(sub, func(rel, content string) error {
			out, rerr := render(content, data)
			if rerr != nil {
				return rerr
			}
			cleanRel := filepath.ToSlash(filepath.Clean(strings.TrimSuffix(rel, ".tmpl")))
			// 仅过滤基础 starter 层：minimal 不继承未读取的进阶层配置模板；
			// 叠加层若显式提供同名配置仍可覆盖/引入（ADR-087）。
			if tpl == TemplateMinimal && sub == "starter" && isMinimalOmittedConfig(cleanRel) {
				return nil
			}
			filesByRel[cleanRel] = out
			return nil
		}); err != nil {
			return nil, err
		}
	}
	// 交付应用侧 AI 技能（只读内嵌 .md，不经 text/template 渲染，避免示例中的模板记号冲突）。
	skillFiles, err := appAISkillFiles()
	if err != nil {
		return nil, err
	}
	skillHashes := make(map[string]string, len(skillFiles))
	for _, sf := range skillFiles {
		filesByRel[sf.rel] = sf.out
		skillHashes[sf.rel] = aiSkillContentHash(sf.out)
	}
	if manifestRaw, merr := marshalAISkillManifest(skillHashes); merr == nil {
		filesByRel[aiSkillManifestRel] = manifestRaw
	}
	for _, d := range placeholderDirs {
		rel := filepath.ToSlash(filepath.Join(d, ".gitkeep"))
		if _, ok := filesByRel[rel]; !ok {
			filesByRel[rel] = []byte{}
		}
	}
	rels := make([]string, 0, len(filesByRel))
	for rel := range filesByRel {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	files := make([]genFile, 0, len(rels))
	for _, rel := range rels {
		files = append(files, genFile{rel: rel, out: filesByRel[rel]})
	}
	return files, nil
}

// NewProject 生成 Starter 项目（总纲 §12.2 rise new）。
// templateName：minimal（默认，核心层入门，仅生成 config/database.yaml 与最小 .env.example）/
// api（生产设施）/ web / admin——web 与 admin 叠加模板渲染、静态资源与首页；
// admin 额外生成 /admin 页面。
func NewProject(root, module, version, templateName string) error {
	if module == "" {
		return errs.NewError("invalid_argument", "rise new: 模块路径不能为空")
	}
	tpl, err := normalizeTemplate(templateName)
	if err != nil {
		return err
	}
	if _, err := os.Stat(root); err == nil {
		entries, _ := os.ReadDir(root)
		if len(entries) > 0 {
			return errs.NewError("invalid_argument", "rise new: 目标目录非空: "+root)
		}
	}
	files, err := renderProjectFiles(module, version, tpl)
	if err != nil {
		return err
	}
	if err := writeGeneratedFiles(root, files); err != nil {
		return err
	}
	fmt.Printf("已生成 %s（模块 %s，版本 %s，模板 %s）\n下一步：\n  cd %s\n  go mod tidy\n  go run . serve\n",
		root, module, version, tpl, root)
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

// sensitiveResponseColumn 返回凭据秘密列：不得进入 CRUD 响应 DTO。
// 仅覆盖秘密凭据，避免把 status/amount/role_id/tenant_id 等业务安全列误隐藏。
func sensitiveResponseColumn(col string) bool {
	switch col {
	case "password", "passwd", "pwd", "password_hash", "secret", "token", "api_key", "private_key",
		"credential", "credentials":
		return true
	}
	for _, suffix := range []string{
		"_password", "_passwd", "_secret", "_token", "_api_key", "_private_key",
		"_credential", "_credentials",
	} {
		if strings.HasSuffix(col, suffix) {
			return true
		}
	}
	return false
}

// sensitiveUpdateColumn 返回默认不应进入 PUT 更新链路的敏感/安全边界列名；
// 开发者可通过 --field 显式 `updatable` / `no-update` 标记覆盖默认策略。
func sensitiveUpdateColumn(col string) bool {
	switch col {
	case "password", "passwd", "pwd", "password_hash", "secret", "token", "api_key", "private_key",
		"credential", "credentials", "amount", "balance", "points", "integral",
		"status", "state", "role", "role_id", "permission", "permissions",
		"tenant_id", "user_id", "owner_id", "org_id", "organization_id", "dept_id", "department_id",
		"created_by", "updated_by", "created_at", "updated_at", "deleted_at", "is_admin":
		return true
	}
	for _, suffix := range []string{
		"_password", "_passwd", "_secret", "_token", "_api_key", "_private_key",
		"_credential", "_credentials", "_status", "_amount", "_balance", "_points",
	} {
		if strings.HasSuffix(col, suffix) {
			return true
		}
	}
	return false
}

func hasConcreteUpdateRule(tag string) bool {
	for _, rule := range strings.Split(tag, ",") {
		rule = strings.TrimSpace(rule)
		if rule != "" && rule != "omitempty" {
			return true
		}
	}
	return false
}

func updateInvalidSample(col, typ string, size, minLen int, tag string) string {
	if !hasConcreteUpdateRule(tag) {
		return ""
	}
	switch typ {
	case "string":
		if col == "email" {
			return `"not-an-email"`
		}
		if minLen > 1 {
			return strconv.Quote(strings.Repeat("a", minLen-1))
		}
		return strconv.Quote(strings.Repeat("a", size+1))
	case "text":
		if minLen > 1 {
			return strconv.Quote(strings.Repeat("a", minLen-1))
		}
	case "uuid":
		return `"not-a-uuid"`
	}
	return ""
}

// parseFieldSpec 解析单字段：name:type[:size][:min=N][:default=V][:unique][:updatable|no-update][:ref=table.col][:belongs=Struct][:ondelete=Action][:onupdate=Action]。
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
	updatable, updateSet := true, false
	nullable, nullableSet := false, false
	for _, raw := range parts[2:] {
		p := strings.TrimSpace(raw)
		if p == "" {
			return Field{}, fieldErr("--field 规格 %q 含空参数", spec)
		}
		switch {
		case p == "unique":
			unique = true
		case p == "nullable":
			if nullableSet {
				return Field{}, fieldErr("--field 字段 %q 重复声明 nullable", col)
			}
			nullable = true
			nullableSet = true
		case p == "updatable" || p == "no-update":
			if updateSet {
				return Field{}, fieldErr("--field 字段 %q 重复声明更新策略", col)
			}
			updatable = p == "updatable"
			updateSet = true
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

	if !updateSet && sensitiveUpdateColumn(col) {
		updatable = false
	}
	chain := func(base string) string {
		if hasDefault {
			base += fmt.Sprintf(".Default(%q)", defaultVal)
		}
		return base
	}
	f := Field{Column: col, Name: name, Updatable: updatable, Sensitive: sensitiveResponseColumn(col)}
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
	f.Nullable = nullable
	if nullable {
		f.MigrationDef += ".Nullable()"
		if !hasDefault {
			f.CreateValidateTag = nullableCreateTag(f.CreateValidateTag)
		}
	}
	f.ModelTag = fmt.Sprintf(`db:"%s" json:"%s"`, col, col)
	if hasDefault {
		f.ModelTag += fmt.Sprintf(` default:"%s"`, defaultVal)
	}
	f.UpdateInvalidSample = updateInvalidSample(col, typ, size, minLen, f.UpdateValidateTag)
	return f, nil
}

// nullableCreateTag 将可空字段创建校验的 required 放宽为 omitempty（保留其余规则）。
func nullableCreateTag(tag string) string {
	if tag == "" {
		return ""
	}
	parts := strings.Split(tag, ",")
	out := make([]string, 0, len(parts))
	replaced := false
	for _, p := range parts {
		if p == "required" {
			if !replaced {
				out = append(out, "omitempty")
				replaced = true
			}
			continue
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ",")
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

// modelTypeDeclared reports whether app/<moduleDir>/model declares type <name> struct.
func modelTypeDeclared(root, moduleDir, name string) bool {
	dir := filepath.Join(root, "app", moduleDir, "model")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, entry.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok || ts.Name == nil || ts.Name.Name != name {
					continue
				}
				if _, ok := ts.Type.(*ast.StructType); ok {
					return true
				}
			}
		}
	}
	return false
}

// detectTargetRepoTP51 reads the generated target service repo options for relation child repos.
func detectTargetRepoTP51(root, moduleDir, refTable, targetType string) bool {
	path := filepath.Join(root, "app", moduleDir, "service", strings.TrimSpace(refTable)+".go")
	raw, err := os.ReadFile(path) //nolint:gosec // path 限定为当前生成项目的 app/<moduleDir>/service/<refTable>.go
	if err != nil {
		return false
	}
	text := string(raw)
	if !strings.HasPrefix(text, "// Code generated by rise. DO NOT EDIT.") {
		return false
	}
	return strings.Contains(text, "func new"+targetType+"Repo(") &&
		strings.Contains(text, "orm.WithTP51Timestamps[model."+targetType+"]()")
}

// MakeCRUD 一次生成 controller/service/model/validate/migration/测试（总纲 §12.2）。
func MakeCRUD(root, module, moduleDir, name string, fieldSpecs ...string) error {
	return MakeCRUDWithOptions(root, module, moduleDir, name, CRUDOptions{}, fieldSpecs...)
}

// MakeCRUDWithOptions 带显式生成选项的资源/CRUD 生成（--uuid、--auth=none、--timestamps=tp51）；
// 默认行为与 MakeCRUD 一致（int64 主键、auth=required、laravel 时间戳列）。
func MakeCRUDWithOptions(root, module, moduleDir, name string, opts CRUDOptions, fieldSpecs ...string) error {
	if err := validateStructName(name); err != nil {
		return err
	}
	timestamps := opts.Timestamps
	switch timestamps {
	case "", "laravel":
		timestamps = "laravel"
	case "tp51":
	default:
		return errs.NewError("invalid_argument",
			fmt.Sprintf("make:resource: --timestamps 仅支持 laravel|tp51，得到 %q", opts.Timestamps))
	}
	dir, err := normalizeModuleDir(moduleDir)
	if err != nil {
		return err
	}
	moduleDir = dir
	if err := validateModulePackageName(moduleDir); err != nil {
		return err
	}
	if err := checkResourceRouteConflict(root, moduleDir, parseName(name)); err != nil {
		return err
	}
	if module == "" {
		module, err = projectModulePath(root)
		if err != nil {
			return err
		}
	}
	fields, err := parseFields(fieldSpecs)
	if err != nil {
		return err
	}
	relations, err := buildRelations(fields)
	if err != nil {
		return err
	}
	for i := range relations {
		rel := &relations[i]
		if !modelTypeDeclared(root, moduleDir, rel.TargetType) {
			return errs.NewError("invalid_argument", fmt.Sprintf(
				"make:resource: belongs 目标模型 %s 不存在于 app/%s/model；请先执行 rise make:resource %s --dir %s",
				rel.TargetType, moduleDir, rel.TargetType, moduleDir))
		}
		rel.TargetTP51 = detectTargetRepoTP51(root, moduleDir, rel.RefTable, rel.TargetType)
	}
	data := Data{
		Module:     module,
		Name:       name,
		Table:      parseName(name),
		ModuleDir:  moduleDir,
		Fields:     fields,
		Relations:  relations,
		UUIDPK:     opts.UUIDPK,
		AuthNone:   opts.AuthNone,
		Timestamps: timestamps,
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
		{"crud/controller_test.go.tmpl", fmt.Sprintf("app/%s/controller/%s_test.go", moduleDir, data.Table)},
		{"crud/service_integration_test.go.tmpl", fmt.Sprintf("app/%s/service/%s_integration_test.go", moduleDir, data.Table)},
		{"crud/migration.go.tmpl", fmt.Sprintf("database/migrations/%s_create_%s.go", num, data.Table)},
		{"crud/routes.go.tmpl", fmt.Sprintf("app/%s/routes/%s.go", moduleDir, data.Table)},
		{"crud/routes_test.go.tmpl", fmt.Sprintf("app/%s/routes/%s_test.go", moduleDir, data.Table)},
	}
	files := make([]genFile, 0, len(targets))
	for _, t := range targets {
		content, err := templatesRead(t.tmpl)
		if err != nil {
			return err
		}
		out, err := render(content, data)
		if err != nil {
			return err
		}
		files = append(files, genFile{rel: t.rel, out: out})
	}
	regMode, regRel, regContent, err := prepareMigrationsRegistry(root, name)
	if err != nil {
		return err
	}
	modFile, modUpd, modSkipped, err := prepareModuleEntry(root, module, moduleDir, &moduleResource{Name: name, AuthNone: opts.AuthNone})
	if err != nil {
		return err
	}
	mgFile, mgUpd, err := prepareModulesGen(root, module, moduleDir)
	if err != nil {
		return err
	}
	cfgFile, err := prepareModuleConfig(root, moduleDir)
	if err != nil {
		return err
	}
	newFiles := make([]genFile, 0, len(files)+4)
	newFiles = append(newFiles, files...)
	updates := make([]genUpdate, 0, 3)
	if modFile != nil {
		newFiles = append(newFiles, *modFile)
	}
	if modUpd != nil {
		updates = append(updates, *modUpd)
	}
	if mgFile != nil {
		newFiles = append(newFiles, *mgFile)
	}
	if mgUpd != nil {
		updates = append(updates, *mgUpd)
	}
	if cfgFile != nil {
		newFiles = append(newFiles, *cfgFile)
	}
	if regMode == "create" {
		newFiles = append(newFiles, genFile{rel: regRel, out: regContent})
	}
	if regMode == "update" {
		target, terr := safeProjectPath(root, regRel)
		if terr != nil {
			return terr
		}
		old, rerr := os.ReadFile(target) //nolint:gosec // target 由 safeProjectPath 限定在项目根内
		if rerr != nil {
			return errs.Wrap(rerr, "internal_error", "rise: 读取迁移清单失败: "+regRel)
		}
		updates = append(updates, genUpdate{rel: regRel, old: old, out: regContent})
	}
	if err := writeGeneratedTransaction(root, newFiles, updates); err != nil {
		return err
	}
	if regMode == "legacy" {
		fmt.Printf("提示：%s 缺少 rise:generated 标记区，未自动登记 Migration%sCreate；请手工加入 migrations.All()。\n", regRel, name)
	}
	if modSkipped {
		if opts.AuthNone {
			fmt.Printf("提示：%s 已存在且非生成文件，未修改；请手工实现 Register 并调用 moduleRoutes.Register%sRoutes(g, ctrl)（或在模块入口登记），否则路由不会自动生效。\n", moduleEntryRel(moduleDir), name)
		} else {
			fmt.Printf("提示：%s 已存在且非生成文件，未修改；请手工实现 Register 并调用 moduleRoutes.Register%sRoutes(g, ctrl, auth)（或在模块入口登记），否则路由不会自动生效。\n", moduleEntryRel(moduleDir), name)
		}
	}
	if !bootstrapCallsRegisterModules(root) {
		fmt.Printf("提示：bootstrap/app.go 未调用 registerModules；已生成/维护 %s 与 %s，请在 app.Routes 中改为 registerModules(r, db, routes.RequireAuth)（新项目模板已自动接线）。\n", moduleEntryRel(moduleDir), modulesGenRel)
	}
	if opts.AuthNone {
		fmt.Printf("警告：--auth=none 仅限本地学习/原型，禁止生产使用；%s 路由未接入认证包装（文件头 //rise:auth=none，doctor --security 会告警）。默认请使用 --auth=required。\n", name)
	}
	fmt.Printf("已生成 %s 资源 CRUD（auth=%s, timestamps=%s；migration %s_create_%s）；已自动维护 %s 与 %s（不修改 bootstrap/app.go 或根 routes）。路由位于 %s/app/%s/routes/%s.go。\n",
		name, authLabel(opts.AuthNone), timestamps, num, data.Table, moduleEntryRel(moduleDir), modulesGenRel, module, moduleDir, data.Table)
	return nil
}

func authLabel(authNone bool) string {
	if authNone {
		return "none"
	}
	return "required"
}

const (
	migrationsRegistryRel = "database/migrations/migrations.go"
	migrationsGenBegin    = "// rise:generated:begin"
	migrationsGenEnd      = "// rise:generated:end"
)

// prepareMigrationsRegistry 计算 CRUD 迁移注册结果：
// update=标记区追加；create=旧项目缺文件时创建带标记清单；legacy=无标记旧文件不自动改（保持原行为）。
func prepareMigrationsRegistry(root, typeName string) (mode, rel string, content []byte, err error) {
	rel = migrationsRegistryRel
	target, err := safeProjectPath(root, rel)
	if err != nil {
		return "", "", nil, err
	}
	raw, err := os.ReadFile(target) //nolint:gosec // target 为 safeProjectPath 校验后的项目迁移清单路径
	if os.IsNotExist(err) {
		tmpl, terr := templatesRead("starter/database/migrations/migrations.go.tmpl")
		if terr != nil {
			return "", "", nil, terr
		}
		updated, ierr := appendGeneratedMigration([]byte(tmpl), typeName)
		if ierr != nil {
			return "", "", nil, ierr
		}
		return "create", rel, updated, nil
	}
	if err != nil {
		return "", "", nil, errs.Wrap(err, "internal_error", "rise: 读取迁移清单失败: "+rel)
	}
	text := string(raw)
	hasBegin := strings.Contains(text, migrationsGenBegin)
	hasEnd := strings.Contains(text, migrationsGenEnd)
	if !hasBegin && !hasEnd {
		return "legacy", rel, nil, nil
	}
	updated, ierr := appendGeneratedMigration(raw, typeName)
	if ierr != nil {
		return "", "", nil, ierr
	}
	return "update", rel, updated, nil
}

func appendGeneratedMigration(raw []byte, typeName string) ([]byte, error) {
	s := string(raw)
	if strings.Count(s, migrationsGenBegin) != 1 || strings.Count(s, migrationsGenEnd) != 1 {
		return nil, errs.NewError("invalid_argument", "rise: migrations.go 的 rise:generated 标记必须各出现一次")
	}
	beginIdx := strings.Index(s, migrationsGenBegin)
	endIdx := strings.Index(s, migrationsGenEnd)
	if endIdx < beginIdx {
		return nil, errs.NewError("invalid_argument", "rise: migrations.go 的 rise:generated 标记顺序非法")
	}
	entryName := fmt.Sprintf("Migration%sCreate{}", typeName)
	if strings.Contains(s[beginIdx:endIdx], entryName) {
		return raw, nil
	}
	lineStart := strings.LastIndex(s[:endIdx], "\n") + 1
	indent := s[lineStart:endIdx]
	entry := indent + entryName + ",\n"
	return []byte(s[:lineStart] + entry + s[lineStart:]), nil
}

func writeFileAtomic(target string, content []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".rise-migrations-*")
	if err != nil {
		return errs.Wrap(err, "internal_error", "rise: 写迁移清单临时文件失败")
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return errs.Wrap(err, "internal_error", "rise: 写迁移清单失败")
	}
	if err := tmp.Chmod(0o644); err != nil { //nolint:gosec // 生成项目迁移清单为常规 0644 源码文件
		_ = tmp.Close()
		return errs.Wrap(err, "internal_error", "rise: 设置迁移清单权限失败")
	}
	if err := tmp.Close(); err != nil {
		return errs.Wrap(err, "internal_error", "rise: 关闭迁移清单失败")
	}
	if err := os.Rename(tmpName, target); err != nil {
		return errs.Wrap(err, "internal_error", "rise: 替换迁移清单失败")
	}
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

import "github.com/baibanser/risego/v2/schema"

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
	rel := fmt.Sprintf("database/migrations/%s_%s.go", num, name)
	if err := writeGeneratedFiles(root, []genFile{{rel: rel, out: out}}); err != nil {
		return "", err
	}
	target, err := safeProjectPath(root, rel)
	if err != nil {
		return "", err
	}
	return target, nil
}

// MakeModule 创建标准模块骨架 app/<module>/...；不修改 bootstrap/根路由，不覆盖已有文件。
func MakeModule(root, moduleDir string) error {
	if strings.TrimSpace(moduleDir) == "" {
		return errs.NewError("invalid_argument", "make:module: 模块标识符不能为空（如 billing）")
	}
	dir, err := normalizeModuleDir(moduleDir)
	if err != nil {
		return err
	}
	moduleDir = dir
	if moduleDir == "common" {
		return errs.NewError("invalid_argument", "make:module: common 为共享层保留名，不支持作为业务模块生成")
	}
	if err := validateModulePackageName(moduleDir); err != nil {
		return err
	}
	modulePath, err := projectModulePath(root)
	if err != nil {
		return err
	}
	data := Data{Module: modulePath, ModuleDir: moduleDir}
	docOut, err := render(`// Code generated by rise. DO NOT EDIT.

// Package routes 聚合 app/{{.ModuleDir}} 模块的资源路由。
// 资源路由文件由 rise make:resource <Name> --dir {{.ModuleDir}} 生成到本目录；
// 由 bootstrap/modules_gen.go 显式注册（生成器自动维护）。
package routes

const moduleDir = "{{.ModuleDir}}"
`, data)
	if err != nil {
		return err
	}
	testOut, err := render(`// Code generated by rise. DO NOT EDIT.

package routes

import "testing"

func TestModuleSkeleton(t *testing.T) {
	if moduleDir != "{{.ModuleDir}}" {
		t.Fatalf("模块标识符 = %q，期望 %q", moduleDir, "{{.ModuleDir}}")
	}
}
`, data)
	if err != nil {
		return err
	}
	readmeOut, err := render(`<!-- Code generated by rise. DO NOT EDIT. -->
# app/{{.ModuleDir}} 模块

本目录由 rise make:module {{.ModuleDir}} 生成标准骨架；与 make:resource 可任意顺序，已生成骨架幂等跳过/补齐，用户手写文件仍 conflict 拒绝覆盖；生成器会自动创建并维护 app/{{.ModuleDir}}/module.go 与 bootstrap/modules_gen.go 标记区（不修改 bootstrap/app.go 或根 routes/*.go）。

## 目录

- controller/、service/、model/、validate/：模块内业务分层
- routes/：资源路由包（package routes）；运行 rise make:resource <Name> --dir {{.ModuleDir}} 将资源路由生成到本目录

## 边界

- 模块内依赖方向：controller -> service/validate/model；service -> model/app/common；routes -> controller；validate/model 仅依赖框架/标准库。
- 模块间不要直接 import 其他模块的 controller/service/model/validate；业务协作通过接口抽象 + bootstrap 注入，共享内容放 app/common。
- 路由注册函数显式接收认证包装参数（starter 根 routes 包导出 RequireAuth），不依赖根 routes 私有 helper。
- 模块配置：已生成占位 “config/{{.ModuleDir}}.yaml”（仅注释，不覆盖已有配置）；由模块自行定义类型并在 bootstrap 显式 “config.Load[...]("{{.ModuleDir}}")”；env 为 “RISEGO_<MODULE大写>_<Go字段名大写>”（如 billing → RISEGO_BILLING_...）；与全局配置不隐式合并。
- “bootstrap/module_boundary_test.go” 自动校验跨模块与模块内依赖方向；生成资源后运行 “go test ./bootstrap”。

## 接线示例

~~~text
// import 别名避免与根 routes 包重名
import (
    approutes "example.com/yourmodule/app/{{.ModuleDir}}/routes"
    "example.com/yourmodule/app/{{.ModuleDir}}/controller"
    "example.com/yourmodule/app/{{.ModuleDir}}/service"
    rootroutes "example.com/yourmodule/routes"
    "github.com/baibanser/risego/v2"
)

svc := service.New<Name>Service(db)
ctrl := controller.New<Name>Controller(svc)
app.Routes(func(r *risego.Router) {
    r.Group("/api/v1", func(g *risego.Group) {
        approutes.Register<Name>Routes(g, ctrl, rootroutes.RequireAuth)
    })
})
~~~
`, data)
	if err != nil {
		return err
	}
	modFile, _, modSkipped, err := prepareModuleEntry(root, modulePath, moduleDir, nil)
	if err != nil {
		return err
	}
	if modSkipped {
		return errs.NewError("conflict", "rise: 文件已存在，拒绝覆盖: "+moduleEntryRel(moduleDir))
	}
	mgFile, mgUpd, err := prepareModulesGen(root, modulePath, moduleDir)
	if err != nil {
		return err
	}
	cfgFile, err := prepareModuleConfig(root, moduleDir)
	if err != nil {
		return err
	}
	targets := make([]genFile, 0, 11)
	for _, sub := range []string{"controller", "service", "model", "validate", "routes"} {
		rel := fmt.Sprintf("app/%s/%s/.gitkeep", moduleDir, sub)
		target, err := safeProjectPath(root, rel)
		if err != nil {
			return err
		}
		if _, err := os.Stat(target); err == nil {
			continue // 已有占位目录保持幂等
		} else if !os.IsNotExist(err) {
			return errs.Wrap(err, "internal_error", "make:module: 检查占位文件失败")
		}
		targets = append(targets, genFile{rel: rel})
	}
	if modFile != nil {
		targets = append(targets, *modFile)
	}
	for _, cand := range []genFile{
		{rel: fmt.Sprintf("app/%s/routes/doc.go", moduleDir), out: docOut},
		{rel: fmt.Sprintf("app/%s/routes/routes_test.go", moduleDir), out: testOut},
		{rel: fmt.Sprintf("app/%s/README.md", moduleDir), out: readmeOut},
	} {
		skip, err := skipGeneratedExisting(root, cand)
		if err != nil {
			return err
		}
		if !skip {
			targets = append(targets, cand)
		}
	}
	updates := make([]genUpdate, 0, 1)
	if mgFile != nil {
		targets = append(targets, *mgFile)
	}
	if mgUpd != nil {
		updates = append(updates, *mgUpd)
	}
	if cfgFile != nil {
		targets = append(targets, *cfgFile)
	}
	if err := writeGeneratedTransaction(root, targets, updates); err != nil {
		return err
	}
	if !bootstrapCallsRegisterModules(root) {
		fmt.Printf("提示：bootstrap/app.go 未调用 registerModules；已生成/维护 %s 与 %s，请在 app.Routes 中改为 registerModules(r, db, routes.RequireAuth)（新项目模板已自动接线）。\n", moduleEntryRel(moduleDir), modulesGenRel)
	}
	fmt.Printf("已创建模块 %s 骨架（app/%s/...，含 module.go 并登记到 %s）；生成资源：rise make:resource <Name> --dir %s（自动维护模块入口与注册表，不修改 bootstrap/app.go/根 routes）\n",
		moduleDir, moduleDir, modulesGenRel, moduleDir)
	return nil
}

// MakeSimple 生成可独立编译的单项最小骨架（make:model/service/controller/validate）；
// 模板不引用同层其他生成文件；完整 CRUD 请使用 MakeCRUDWithOptions / rise make:resource。
func MakeSimple(root, module, moduleDir, name, tmpl string) error {
	if err := validateStructName(name); err != nil {
		return err
	}
	dir, err := normalizeModuleDir(moduleDir)
	if err != nil {
		return err
	}
	moduleDir = dir
	data := Data{Module: module, Name: name, Table: parseName(name), ModuleDir: moduleDir}
	content, err := templatesRead(tmpl)
	if err != nil {
		return err
	}
	rel := tmplRelPath(tmpl, moduleDir, data.Table)
	if rel == "" {
		return errs.NewError("invalid_argument", "rise: 不支持单项生成模板 "+tmpl)
	}
	out, err := render(content, data)
	if err != nil {
		return err
	}
	if err := writeGeneratedFiles(root, []genFile{{rel: rel, out: out}}); err != nil {
		return err
	}
	target, err := safeProjectPath(root, rel)
	if err != nil {
		return err
	}
	fmt.Printf("已生成 %s（最小骨架；完整 CRUD 请使用 rise make:resource <Name> --dir %s）\n", target, moduleDir)
	return nil
}

// tmplRelPath 单项模板 → 项目内相对路径（随 --dir 模块目录生成）。
func tmplRelPath(tmpl, moduleDir, table string) string {
	switch tmpl {
	case "simple/model.go.tmpl":
		return fmt.Sprintf("app/%s/model/%s.go", moduleDir, table)
	case "simple/service.go.tmpl":
		return fmt.Sprintf("app/%s/service/%s.go", moduleDir, table)
	case "simple/controller.go.tmpl":
		return fmt.Sprintf("app/%s/controller/%s.go", moduleDir, table)
	case "simple/validate.go.tmpl":
		return fmt.Sprintf("app/%s/validate/%s.go", moduleDir, table)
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
