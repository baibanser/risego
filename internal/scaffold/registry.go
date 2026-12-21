package scaffold

import (
	"bytes"
	"fmt"
	"go/format"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

const (
	modulesGenRel    = "bootstrap/modules_gen.go"
	modulesGenTmpl   = "starter/bootstrap/modules_gen.go.tmpl"
	moduleEntryTmpl  = "module/module.go.tmpl"
	modulesImpBegin  = "// <rise:module-imports>"
	modulesImpEnd    = "// </rise:module-imports>"
	modulesListBegin = "// <rise:modules>"
	modulesListEnd   = "// </rise:modules>"
	moduleImpBegin   = "// <rise:imports>"
	moduleImpEnd     = "// </rise:imports>"
	moduleResBegin   = "// <rise:resources>"
	moduleResEnd     = "// </rise:resources>"
)

// genUpdate 表示对已有生成文件的原子替换（old 用于失败回滚）。
type genUpdate struct {
	rel string
	old []byte
	out []byte
}

// moduleResource 是需要在模块入口登记的一条资源路由。
type moduleResource struct {
	Name     string
	AuthNone bool
}

func moduleEntryRel(moduleDir string) string {
	return fmt.Sprintf("app/%s/module.go", moduleDir)
}

// validateModulePackageName 拒绝不能作为 Go 包名的模块目录（关键字/main/common）。
func validateModulePackageName(moduleDir string) error {
	if moduleDir == "common" {
		return errs.NewError("invalid_argument", "module: common 为共享层保留名，不支持作为业务模块生成")
	}
	if moduleDir == "main" || token.Lookup(moduleDir).IsKeyword() {
		return errs.NewError("invalid_argument", fmt.Sprintf("module: 模块标识符 %q 不能作为 Go 包名（保留字/main 不可用）", moduleDir))
	}
	return nil
}

// projectModulePath 从项目 go.mod 读取 Go 模块路径（用于生成 bootstrap/modules_gen.go）。
func projectModulePath(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // root 为受控生成项目根目录
	if err != nil {
		return "", errs.Wrap(err, "invalid_argument", "rise: 无法读取 go.mod，无法确定模块路径")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			mod := strings.Trim(fields[1], "\"")
			if mod != "" {
				return mod, nil
			}
		}
	}
	return "", errs.NewError("invalid_argument", "rise: go.mod 缺少 module 声明，无法生成模块注册表")
}

// formatGenerated 格式化生成 Go 代码；格式化失败说明生成内容非法，需整体失败。
func formatGenerated(rel string, src []byte) ([]byte, error) {
	out, err := format.Source(src)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "rise: 生成代码格式化失败: "+rel)
	}
	return out, nil
}

func validateMarkerPair(src []byte, begin, end string) error {
	s := string(src)
	if strings.Count(s, begin) != 1 || strings.Count(s, end) != 1 {
		return errs.NewError("invalid_argument", "rise: 生成文件标记区缺失或重复: "+begin)
	}
	if strings.Index(s, end) < strings.Index(s, begin) {
		return errs.NewError("invalid_argument", "rise: 生成文件标记区顺序非法: "+begin)
	}
	return nil
}

// updateMarkerRegion 在成对标记区末尾按缩进插入 entry；dedupe 非空且文件已包含时幂等跳过。
func updateMarkerRegion(src []byte, begin, end, dedupe, entry string) ([]byte, bool, error) {
	if err := validateMarkerPair(src, begin, end); err != nil {
		return nil, false, err
	}
	s := string(src)
	if dedupe != "" && strings.Contains(s, dedupe) {
		return src, false, nil
	}
	bIdx := strings.Index(s, begin)
	eIdx := strings.Index(s, end)
	if eIdx < bIdx {
		return nil, false, errs.NewError("invalid_argument", "rise: 生成文件标记区顺序非法: "+begin)
	}
	lineStart := strings.LastIndex(s[:eIdx], "\n") + 1
	indent := s[lineStart:eIdx]
	if strings.TrimSpace(indent) != "" {
		indent = ""
	}
	var block strings.Builder
	for _, line := range strings.Split(entry, "\n") {
		if line == "" {
			continue
		}
		block.WriteString(indent)
		block.WriteString(line)
		block.WriteByte('\n')
	}
	out := s[:lineStart] + block.String() + s[lineStart:]
	return []byte(out), true, nil
}

// renderModuleEntry 渲染模块入口（可附带第一条资源注册）并格式化。
func renderModuleEntry(module, moduleDir string, resource *moduleResource) ([]byte, error) {
	tmpl, err := templatesRead(moduleEntryTmpl)
	if err != nil {
		return nil, err
	}
	out, err := render(tmpl, Data{Module: module, ModuleDir: moduleDir})
	if err != nil {
		return nil, err
	}
	if resource != nil {
		out, err = addModuleResource(out, module, moduleDir, resource)
		if err != nil {
			return nil, err
		}
	}
	return formatGenerated(moduleEntryRel(moduleDir), out)
}

// addModuleResource 向已有模块入口的 import/resources 标记区追加资源注册（幂等）。
func addModuleResource(src []byte, module, moduleDir string, resource *moduleResource) ([]byte, error) {
	name := resource.Name
	base := module + "/app/" + moduleDir
	imports := []struct {
		alias string
		path  string
	}{
		{"moduleRoutes", base + "/routes"},
		{"moduleController", base + "/controller"},
		{"moduleService", base + "/service"},
	}
	out := src
	for _, im := range imports {
		var err error
		out, _, err = updateMarkerRegion(out, moduleImpBegin, moduleImpEnd, strconv.Quote(im.path), im.alias+" "+strconv.Quote(im.path))
		if err != nil {
			return nil, err
		}
	}
	authArg := ", auth"
	if resource.AuthNone {
		authArg = ""
	}
	call := fmt.Sprintf("moduleRoutes.Register%sRoutes(g, moduleController.New%sController(moduleService.New%sService(db))%s)", name, name, name, authArg)
	var err error
	out, _, err = updateMarkerRegion(out, moduleResBegin, moduleResEnd, "Register"+name+"Routes(", call)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func hasAnyModuleEntryMarker(src []byte) bool {
	s := string(src)
	return strings.Contains(s, moduleImpBegin) || strings.Contains(s, moduleImpEnd) ||
		strings.Contains(s, moduleResBegin) || strings.Contains(s, moduleResEnd)
}

const (
	riseGeneratedHeader = "// Code generated by rise. DO NOT EDIT."
	riseReadmeMarker    = "<!-- Code generated by rise. DO NOT EDIT. -->"
)

// isRiseGeneratedArtifact reports whether an existing module skeleton file was generated by rise.
func isRiseGeneratedArtifact(rel string, raw []byte) bool {
	text := string(raw)
	switch {
	case strings.HasSuffix(rel, ".gitkeep"):
		return len(bytes.TrimSpace(raw)) == 0
	case strings.HasSuffix(rel, ".go"):
		return strings.HasPrefix(text, riseGeneratedHeader)
	case strings.HasSuffix(rel, "README.md"):
		return strings.HasPrefix(text, riseReadmeMarker) ||
			(strings.Contains(text, "本目录由 rise make:module ") && strings.Contains(text, "生成标准骨架"))
	default:
		return false
	}
}

// skipGeneratedExisting returns true when target already exists as a rise-generated artifact.
// Existing user-authored files are not skipped so the write transaction reports conflict.
func skipGeneratedExisting(root string, f genFile) (bool, error) {
	target, err := safeProjectPath(root, f.rel)
	if err != nil {
		return false, err
	}
	raw, rerr := os.ReadFile(target) //nolint:gosec // target is constrained inside project root
	if os.IsNotExist(rerr) {
		return false, nil
	}
	if rerr != nil {
		return false, errs.Wrap(rerr, "internal_error", "rise: 读取已有模块文件失败: "+f.rel)
	}
	return isRiseGeneratedArtifact(filepath.ToSlash(filepath.Clean(f.rel)), raw), nil
}

// prepareModuleEntry 计算模块入口的创建/更新；已有用户手写文件（无生成标记）不覆盖并返回 skipped=true。
func prepareModuleEntry(root, module, moduleDir string, resource *moduleResource) (newFile *genFile, update *genUpdate, skipped bool, err error) {
	rel := moduleEntryRel(moduleDir)
	target, err := safeProjectPath(root, rel)
	if err != nil {
		return nil, nil, false, err
	}
	raw, rerr := os.ReadFile(target) //nolint:gosec // target 由 safeProjectPath 限定在项目根内
	if os.IsNotExist(rerr) {
		out, rerr2 := renderModuleEntry(module, moduleDir, resource)
		if rerr2 != nil {
			return nil, nil, false, rerr2
		}
		return &genFile{rel: rel, out: out}, nil, false, nil
	}
	if rerr != nil {
		return nil, nil, false, errs.Wrap(rerr, "internal_error", "rise: 读取模块入口失败: "+rel)
	}
	if !hasAnyModuleEntryMarker(raw) {
		return nil, nil, true, nil // 用户手写 module.go：不修改，由调用方提示
	}
	for _, pair := range [][2]string{
		{moduleImpBegin, moduleImpEnd},
		{moduleResBegin, moduleResEnd},
	} {
		if err := validateMarkerPair(raw, pair[0], pair[1]); err != nil {
			return nil, nil, false, err
		}
	}
	if resource == nil {
		return nil, nil, false, nil
	}
	out, err := addModuleResource(raw, module, moduleDir, resource)
	if err != nil {
		return nil, nil, false, err
	}
	out, err = formatGenerated(rel, out)
	if err != nil {
		return nil, nil, false, err
	}
	if bytes.Equal(raw, out) {
		return nil, nil, false, nil
	}
	return nil, &genUpdate{rel: rel, old: raw, out: out}, false, nil
}

// addModuleToRegistry 向 modules_gen.go 的 import 与模块调用标记区登记模块（幂等）。
func addModuleToRegistry(src []byte, alias, importPath, moduleDir string) ([]byte, bool, error) {
	out, ch1, err := updateMarkerRegion(src, modulesImpBegin, modulesImpEnd, strconv.Quote(importPath), alias+" "+strconv.Quote(importPath))
	if err != nil {
		return nil, false, err
	}
	call := alias + ".Register(g, db, auth)"
	out, ch2, err := updateMarkerRegion(out, modulesListBegin, modulesListEnd, call, call)
	if err != nil {
		return nil, false, err
	}
	return out, ch1 || ch2, nil
}

// prepareModulesGen 计算 bootstrap/modules_gen.go 的创建/更新；已有文件标记区异常直接失败。
func prepareModulesGen(root, module, moduleDir string) (newFile *genFile, update *genUpdate, err error) {
	rel := modulesGenRel
	target, err := safeProjectPath(root, rel)
	if err != nil {
		return nil, nil, err
	}
	alias := "mod_" + moduleDir
	importPath := module + "/app/" + moduleDir
	raw, rerr := os.ReadFile(target) //nolint:gosec // target 由 safeProjectPath 限定在项目根内
	if os.IsNotExist(rerr) {
		tmpl, terr := templatesRead(modulesGenTmpl)
		if terr != nil {
			return nil, nil, terr
		}
		base, terr := render(tmpl, Data{Module: module})
		if terr != nil {
			return nil, nil, terr
		}
		out, _, aerr := addModuleToRegistry(base, alias, importPath, moduleDir)
		if aerr != nil {
			return nil, nil, aerr
		}
		out, ferr := formatGenerated(rel, out)
		if ferr != nil {
			return nil, nil, ferr
		}
		return &genFile{rel: rel, out: out}, nil, nil
	}
	if rerr != nil {
		return nil, nil, errs.Wrap(rerr, "internal_error", "rise: 读取模块注册表失败: "+rel)
	}
	for _, pair := range [][2]string{
		{modulesImpBegin, modulesImpEnd},
		{modulesListBegin, modulesListEnd},
	} {
		if err := validateMarkerPair(raw, pair[0], pair[1]); err != nil {
			return nil, nil, err
		}
	}
	out, changed, err := addModuleToRegistry(raw, alias, importPath, moduleDir)
	if err != nil {
		return nil, nil, err
	}
	if !changed {
		return nil, nil, nil
	}
	out, err = formatGenerated(rel, out)
	if err != nil {
		return nil, nil, err
	}
	if bytes.Equal(raw, out) {
		return nil, nil, nil
	}
	return nil, &genUpdate{rel: rel, old: raw, out: out}, nil
}

// bootstrapCallsRegisterModules 检查现有 bootstrap/app.go 是否已调用模块注册表（不修改旧项目 app.go）。
func bootstrapCallsRegisterModules(root string) bool {
	raw, err := os.ReadFile(filepath.Join(root, "bootstrap", "app.go")) //nolint:gosec // root 为受控生成项目根目录
	if err != nil {
		return true // 不存在 app.go（如自定义项目）不追加迁移提示
	}
	return strings.Contains(string(raw), "registerModules(")
}

// writeGeneratedTransaction 执行“已有生成文件原子替换 + 新文件 O_EXCL 写入”的多文件事务：
// 先全量预检路径/冲突，再写已有更新，最后写新文件；任一步失败回滚本次所有变更。
func writeGeneratedTransaction(root string, newFiles []genFile, updates []genUpdate) error {
	seen := make(map[string]bool, len(newFiles)+len(updates))
	for _, f := range newFiles {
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
	}
	for _, u := range updates {
		target, err := safeProjectPath(root, u.rel)
		if err != nil {
			return err
		}
		cleanRel := filepath.ToSlash(filepath.Clean(u.rel))
		if seen[cleanRel] {
			return errs.NewError("invalid_argument", "rise: 生成目标重复: "+cleanRel)
		}
		seen[cleanRel] = true
		st, err := os.Stat(target)
		if err != nil {
			if os.IsNotExist(err) {
				return errs.NewError("conflict", "rise: 更新目标不存在: "+cleanRel)
			}
			return errs.Wrap(err, "internal_error", "rise: 检查更新目标失败: "+cleanRel)
		}
		if st.IsDir() {
			return errs.NewError("conflict", "rise: 更新目标不是文件: "+cleanRel)
		}
	}
	applied := make([]genUpdate, 0, len(updates))
	restore := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			target, err := safeProjectPath(root, applied[i].rel)
			if err != nil {
				continue
			}
			_ = writeFileAtomic(target, applied[i].old)
		}
	}
	for _, u := range updates {
		if bytes.Equal(u.old, u.out) {
			continue
		}
		target, err := safeProjectPath(root, u.rel)
		if err != nil {
			restore()
			return err
		}
		if err := writeFileAtomic(target, u.out); err != nil {
			restore()
			return err
		}
		applied = append(applied, u)
	}
	if len(newFiles) > 0 {
		if err := writeGeneratedFiles(root, newFiles); err != nil {
			restore()
			return err
		}
	}
	return nil
}
