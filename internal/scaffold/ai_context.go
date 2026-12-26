package scaffold

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// AISyncResult 汇总 rise ai:sync 对应用侧 AI 资产的变更（供文本与 --json 输出复用）。
type AISyncResult struct {
	Root      string   `json:"root"`
	Created   []string `json:"created"`   // 本次新建的文件（相对 root 的 slash 路径）
	Updated   []string `json:"updated"`   // 内容有变化并已覆盖的文件
	Unchanged []string `json:"unchanged"` // 已存在且内容一致、无需写入的文件
	Skipped   []string `json:"skipped"`   // 已存在但为保护本地修改而跳过的文件（AGENTS.md/CLAUDE.md 或用户改过的托管 Skill）
}

const (
	risegoModulePath   = "github.com/baibanser/risego/v2"
	aiSkillManifestRel = ".agents/skills/.risego-manifest.json"
)

func aiSkillContentHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func isAISkillRel(rel string) bool {
	return strings.HasPrefix(rel, ".agents/skills/") && strings.HasSuffix(rel, "/SKILL.md")
}

// marshalAISkillManifest 序列化托管 Skill 清单（rel → 上次写入内容 sha256）。
func marshalAISkillManifest(m map[string]string) ([]byte, error) {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func loadAISkillManifest(root string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(aiSkillManifestRel))) //nolint:gosec // 受控项目根内只读
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func writeAISkillManifest(root string, m map[string]string) error {
	target, err := safeProjectPath(root, aiSkillManifestRel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // 受控项目目录
		return errs.Wrap(err, "internal_error", "rise ai:sync: 创建托管 Skill 清单目录失败")
	}
	raw, err := marshalAISkillManifest(m)
	if err != nil {
		return errs.Wrap(err, "internal_error", "rise ai:sync: 编码托管 Skill 清单失败")
	}
	return writeFileAtomic(target, raw)
}

// RiseGoDependencyVersion 解析项目 go.mod 中 require 的 risego 模块版本（缺失返回空串）。
func RiseGoDependencyVersion(root string) string {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // 项目根 go.mod 只读解析
	if err != nil {
		return ""
	}
	inRequire := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if line == "require (" {
			inRequire = true
			continue
		}
		if inRequire {
			if line == ")" {
				inRequire = false
				continue
			}
			if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == risegoModulePath {
				return strings.TrimSpace(fields[1])
			}
			continue
		}
		if strings.HasPrefix(line, "require ") {
			fields := strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, "require ")))
			if len(fields) >= 2 && fields[0] == risegoModulePath {
				return strings.TrimSpace(fields[1])
			}
		}
	}
	return ""
}

// compareSemver 比较 vX.Y.Z 形式版本号（忽略预发布后缀；无法解析的段按 0 处理）。
func compareSemver(a, b string) int {
	parse := func(v string) [3]int {
		var out [3]int
		v = strings.TrimSpace(v)
		v = strings.TrimPrefix(v, "v")
		if i := strings.IndexAny(v, "-+"); i >= 0 {
			v = v[:i]
		}
		parts := strings.SplitN(v, ".", 3)
		for i := 0; i < len(out) && i < len(parts); i++ {
			n := 0
			for _, r := range parts[i] {
				if r < '0' || r > '9' {
					break
				}
				n = n*10 + int(r-'0')
			}
			out[i] = n
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < len(pa); i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// appAISkillFiles 返回内嵌的应用侧 16 个 Skills（映射到 .agents/skills/<name>/SKILL.md），按路径排序。
func appAISkillFiles() ([]genFile, error) {
	var out []genFile
	err := walkTemplates("appskills", func(rel, content string) error {
		// 仅交付各子目录的 SKILL.md，忽略可能的辅助说明文件之外的非预期路径。
		if !strings.HasSuffix(rel, "/SKILL.md") {
			return nil
		}
		targetRel := filepath.ToSlash(filepath.Join(".agents", "skills", filepath.FromSlash(rel)))
		out = append(out, genFile{rel: targetRel, out: []byte(content)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	if len(out) == 0 {
		return nil, errs.NewError("internal_error", "rise: 内嵌应用 Skills 为空")
	}
	return out, nil
}

// SyncAIContext 在已有应用根目录同步 AI 资产：
//   - 版本以项目 go.mod 的 risego 依赖版本（或 .risego-version 标记）为准；调用方传入
//     的 CLI 版本低于项目依赖版本时拒绝同步（需先升级 rise CLI）；AGENTS.md 渲染项目实际版本；
//   - 16 个框架托管的 .agents/skills/<name>/SKILL.md 以当前 CLI 内嵌版本刷新；用户本地改过
//     （与 .agents/skills/.risego-manifest.json 记录的哈希不一致）或旧项目缺少 manifest 记录的
//     托管 Skill 默认跳过，force=true 才覆盖（覆盖前写 <file>.bak 备份）；
//   - 项目根 AGENTS.md 与 CLAUDE.md 默认仅在缺失时创建，存在时跳过以保护用户定制；
//     force=true 时覆盖前先写 <file>.bak 备份。
//
// root 必须已存在且为应用项目目录；CLI 入口（findAppRoot）要求 go.mod，库级调用缺 go.mod 时
// 模块名回退为目录名（仅用于测试/嵌入场景）。
func SyncAIContext(root, version string, force bool) (AISyncResult, error) {
	res := AISyncResult{
		Root:      root,
		Created:   []string{},
		Updated:   []string{},
		Unchanged: []string{},
		Skipped:   []string{},
	}
	if strings.TrimSpace(root) == "" {
		return res, errs.NewError("invalid_argument", "rise ai:sync: 项目目录不能为空")
	}
	info, err := os.Stat(root)
	if err != nil {
		return res, errs.Wrap(err, "invalid_argument", "rise ai:sync: 项目目录不可访问")
	}
	if !info.IsDir() {
		return res, errs.NewError("invalid_argument", "rise ai:sync: 目标不是目录: "+root)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return res, errs.Wrap(err, "internal_error", "rise ai:sync: 解析绝对路径失败")
	}
	projectVersion := RiseGoDependencyVersion(absRoot)
	if projectVersion == "" {
		projectVersion = readProjectVersion(absRoot)
	}
	if version != "" && projectVersion != "" {
		switch cmp := compareSemver(version, projectVersion); {
		case cmp < 0:
			return res, errs.NewError("invalid_argument",
				"rise ai:sync: 当前 CLI 版本 "+version+" 低于项目依赖 risego "+projectVersion+"，请先升级 rise CLI")
		case cmp > 0:
			return res, errs.NewError("invalid_argument",
				"rise ai:sync: 当前 CLI 版本 "+version+" 高于项目依赖 risego "+projectVersion+
					"；内嵌 Skills 版本与项目依赖不一致，请安装匹配项目依赖的 rise CLI（go install github.com/baibanser/risego/v2/cmd/rise@"+projectVersion+"）")
		}
	}
	targetVersion := projectVersion
	if targetVersion == "" {
		targetVersion = version
	}
	if targetVersion == "" {
		targetVersion = "unknown"
	}
	module := readAppModulePath(absRoot)
	if module == "" {
		module = filepath.Base(absRoot) // 库级/测试兜底：缺 go.mod 时用目录名
	}
	data := Data{Module: module, Version: targetVersion, Template: readProjectTemplate(absRoot)}
	var files []genFile
	skillFiles, err := appAISkillFiles()
	if err != nil {
		return res, err
	}
	files = append(files, skillFiles...)
	for _, pair := range [][2]string{{"AGENTS.md", "starter/AGENTS.md.tmpl"}, {"CLAUDE.md", "starter/CLAUDE.md.tmpl"}} {
		tmplText, rerr := templatesRead(pair[1])
		if rerr != nil {
			return res, rerr
		}
		out, rerr := render(tmplText, data)
		if rerr != nil {
			return res, rerr
		}
		files = append(files, genFile{rel: pair[0], out: out})
	}

	manifest := loadAISkillManifest(absRoot)
	manifestChanged := false
	for _, f := range files {
		target, serr := safeProjectPath(absRoot, f.rel)
		if serr != nil {
			return res, serr
		}
		old, rerr := os.ReadFile(target) //nolint:gosec // 目标路径受 safeProjectPath 约束在 absRoot 内
		switch {
		case os.IsNotExist(rerr):
			if werr := writeNewFileAtomic(target, f.out); werr != nil {
				return res, werr
			}
			res.Created = append(res.Created, f.rel)
			if isAISkillRel(f.rel) {
				manifest[f.rel] = aiSkillContentHash(f.out)
				manifestChanged = true
			}
		case rerr != nil:
			return res, errs.Wrap(rerr, "internal_error", "rise ai:sync: 读取现有文件失败: "+f.rel)
		case bytes.Equal(old, f.out):
			res.Unchanged = append(res.Unchanged, f.rel)
			if isAISkillRel(f.rel) && manifest[f.rel] != aiSkillContentHash(f.out) {
				manifest[f.rel] = aiSkillContentHash(f.out)
				manifestChanged = true
			}
		default:
			isUserRuleDoc := f.rel == "AGENTS.md" || f.rel == "CLAUDE.md"
			if isUserRuleDoc && !force {
				// AGENTS.md 受管版本块（框架版本）可原子替换，不覆盖用户其余规则。
				if f.rel == "AGENTS.md" {
					if updated, found := replaceAIVersionBlock(old, targetVersion); found {
						if bytes.Equal(updated, old) {
							res.Unchanged = append(res.Unchanged, f.rel)
							continue
						}
						if werr := writeFileAtomic(target, updated); werr != nil {
							return res, werr
						}
						res.Updated = append(res.Updated, f.rel)
						continue
					}
				}
				res.Skipped = append(res.Skipped, f.rel)
				continue
			}
			needBackup := isUserRuleDoc && force
			if isAISkillRel(f.rel) {
				recorded, hasRec := manifest[f.rel]
				if !hasRec {
					// 旧项目无 manifest 记录：无法判定是否本地修改，非 force 保守跳过。
					if !force {
						res.Skipped = append(res.Skipped, f.rel)
						continue
					}
					needBackup = true
				} else if recorded != aiSkillContentHash(old) {
					if !force {
						res.Skipped = append(res.Skipped, f.rel)
						continue
					}
					needBackup = true
				}
			}
			if needBackup {
				if berr := os.WriteFile(target+".bak", old, 0o644); berr != nil { //nolint:gosec // 覆盖前备份用户文件
					return res, errs.Wrap(berr, "internal_error", "rise ai:sync: 备份文件失败: "+f.rel)
				}
			}
			if werr := writeFileAtomic(target, f.out); werr != nil {
				return res, werr
			}
			res.Updated = append(res.Updated, f.rel)
			if isAISkillRel(f.rel) {
				manifest[f.rel] = aiSkillContentHash(f.out)
				manifestChanged = true
			}
		}
	}
	if manifestChanged {
		if merr := writeAISkillManifest(absRoot, manifest); merr != nil {
			return res, merr
		}
	}
	sort.Strings(res.Created)
	sort.Strings(res.Updated)
	sort.Strings(res.Unchanged)
	sort.Strings(res.Skipped)
	return res, nil
}

func readProjectVersion(root string) string {
	raw, err := os.ReadFile(filepath.Join(root, ".risego-version")) //nolint:gosec // 应用根 .risego-version 版本标记只读
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// writeNewFileAtomic 创建不存在的文件（含父目录创建），不覆盖已有文件。
func writeNewFileAtomic(target string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // 常规项目目录权限
		return errs.Wrap(err, "internal_error", "rise ai:sync: 创建目录失败: "+filepath.Dir(target))
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // 常规生成文件权限
	if err != nil {
		return errs.Wrap(err, "internal_error", "rise ai:sync: 写入失败: "+target)
	}
	_, werr := f.Write(content)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(target)
		if werr != nil {
			return errs.Wrap(werr, "internal_error", "rise ai:sync: 写入内容失败: "+target)
		}
		return errs.Wrap(cerr, "internal_error", "rise ai:sync: 关闭文件失败: "+target)
	}
	return nil
}

func readAppModulePath(root string) string {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // 项目根 go.mod 只读解析
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	return ""
}

// aiVersionBlockRe 匹配 AGENTS.md 的受管版本块（如 <!-- risego:version:start v2.1.1 -->...<!-- risego:version:end -->）。
var aiVersionBlockRe = regexp.MustCompile(`(?s)<!-- risego:version:start[^>]*-->.*?<!-- risego:version:end -->`)

// replaceAIVersionBlock 仅替换受管版本块；未找到标记时 found=false（保护用户定制内容）。
func replaceAIVersionBlock(old []byte, version string) ([]byte, bool) {
	loc := aiVersionBlockRe.FindIndex(old)
	if loc == nil {
		return old, false
	}
	block := []byte("<!-- risego:version:start " + version + " -->框架版本 " + version + "<!-- risego:version:end -->")
	out := make([]byte, 0, len(old)-loc[1]+loc[0]+len(block))
	out = append(out, old[:loc[0]]...)
	out = append(out, block...)
	out = append(out, old[loc[1]:]...)
	return out, true
}

// ProjectTemplate 识别生成项目使用的 Starter 模板：优先 .risego-template；
// 旧项目缺失标记时按 bootstrap/app.go 是否装配 TokenAuth 推断 api（进阶层）或 minimal；
// 非 Starter 项目（无标记且无 bootstrap/app.go）返回空串。
func ProjectTemplate(root string) string {
	if raw, err := os.ReadFile(filepath.Join(root, ".risego-template")); err == nil { //nolint:gosec // 受控项目根标记文件
		switch tpl := strings.TrimSpace(string(raw)); tpl {
		case TemplateMinimal, TemplateAPI, TemplateWeb, TemplateAdmin:
			return tpl
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "bootstrap", "app.go")) //nolint:gosec // 受控项目根 bootstrap 只读
	if err != nil {
		return ""
	}
	if strings.Contains(string(raw), "middleware.TokenAuth") {
		return TemplateAPI
	}
	return TemplateMinimal
}

// readProjectTemplate 同 ProjectTemplate，但非 Starter 项目回退 minimal（ai:sync 渲染兜底）。
func readProjectTemplate(root string) string {
	if tpl := ProjectTemplate(root); tpl != "" {
		return tpl
	}
	return TemplateMinimal
}
