// Command skillcheck 校验 .agents/skills 与 api-surface.json 的一致性
// （ADR-021 生态项）：Skill 中引用的包限定公开符号必须真实存在，
// 且按每个 Skill 声明的最低适用版本解析对应已发布 tag 的 api-surface 校验符号可达性，
// 仅拒绝声明版本高于当前开发版本——防止生成过期或超前声明、并允许各 Skill 表达真实最低适用版本。
//
// 用法：
//
//	go run ./internal/skillcheck -skills .agents/skills -surface api-surface.json \
//	    -version "$(git describe --tags --abbrev=0)"
//
// -surface 支持逗号分隔多个清单（如 api-surface.json,storage/s3/api-surface.json）。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// packageSurface api-surface.json 的单包条目（字段缺省为空）。
type packageSurface struct {
	Package    string            `json:"package"`
	Name       string            `json:"name"`
	Types      []string          `json:"types"`
	Funcs      []string          `json:"funcs"`
	Consts     []string          `json:"consts"`
	Vars       []string          `json:"vars"`
	Methods    []string          `json:"methods"`
	Signatures map[string]string `json:"signatures"`
}

// tokenRe 包限定符号：pkg.Symbol（Symbol 首字母大写）。
var tokenRe = regexp.MustCompile(`\b([a-z][a-z0-9]*)\.([A-Z][A-Za-z0-9]*)`)

// qualifiedRe 三段限定引用：pkg.Type.Method。
var qualifiedRe = regexp.MustCompile(`\b([a-z][a-z0-9]*)\.([A-Z][A-Za-z0-9]*)\.([A-Z][A-Za-z0-9]*)`)

// versionRe 声明的最低适用版本：适用版本：v1.4.0+
var versionRe = regexp.MustCompile(`适用版本：\s*v(\d+)\.(\d+)\.(\d+)`)

// surface 已加载的 API 面索引。
type surface struct {
	// byPkg 包名（完整路径）→ 符号名集合。
	byPkg map[string]map[string]bool
	// segToPkgs 包名末段（如 database）→ 完整包名列表。
	segToPkgs map[string][]string
	// methodReceivers 包末段 → 方法名 → 接收者类型列表（识别 pkg.Method() 误用与 pkg.Type.Method 引用）。
	methodReceivers map[string]map[string][]string
	// signatureSyms 包末段 → 符号名 → 是否在 api-surface 的 signatures 中有条目。
	signatureSyms map[string]map[string]bool
	hasSignatures bool
}

func newSurface() *surface {
	return &surface{
		byPkg:           make(map[string]map[string]bool),
		segToPkgs:       make(map[string][]string),
		methodReceivers: make(map[string]map[string][]string),
		signatureSyms:   make(map[string]map[string]bool),
	}
}

func (s *surface) add(p packageSurface) {
	syms := s.byPkg[p.Package]
	if syms == nil {
		syms = make(map[string]bool)
		s.byPkg[p.Package] = syms
	}
	for _, list := range [][]string{p.Types, p.Funcs, p.Consts, p.Vars} {
		for _, sym := range list {
			syms[sym] = true
		}
	}
	seg := p.Name
	if seg == "" {
		seg = p.Package
		if i := strings.LastIndex(seg, "/"); i >= 0 {
			seg = seg[i+1:]
		}
	}
	s.segToPkgs[seg] = appendUnique(s.segToPkgs[seg], p.Package)
	if s.methodReceivers[seg] == nil {
		s.methodReceivers[seg] = make(map[string][]string)
	}
	for _, entry := range p.Methods {
		recv, method, ok := splitMethod(entry)
		if !ok {
			continue
		}
		s.methodReceivers[seg][method] = appendUnique(s.methodReceivers[seg][method], recv)
	}
	for key := range p.Signatures {
		s.hasSignatures = true
		// 保留完整签名键（函数/类型为 Name，方法为 *Type.Method / Type.Method），
		// 不再剥离为裸方法名，避免同包不同类型同名方法互相放行。
		sym := key
		if i := strings.Index(sym, ":"); i >= 0 {
			sym = sym[i+1:]
		}
		if sym == "" {
			continue
		}
		if s.signatureSyms[seg] == nil {
			s.signatureSyms[seg] = make(map[string]bool)
		}
		s.signatureSyms[seg][sym] = true
	}
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// splitMethod 把 "*Backend.Enqueue" / "Backend.Enqueue" 拆为接收者与方名。
func splitMethod(entry string) (recv, method string, ok bool) {
	i := strings.LastIndex(entry, ".")
	if i <= 0 || i == len(entry)-1 {
		return "", "", false
	}
	return entry[:i], entry[i+1:], true
}

func (s *surface) merge(other *surface) {
	for pkg, syms := range other.byPkg {
		dst := s.byPkg[pkg]
		if dst == nil {
			dst = make(map[string]bool)
			s.byPkg[pkg] = dst
		}
		for sym := range syms {
			dst[sym] = true
		}
	}
	for seg, pkgs := range other.segToPkgs {
		for _, pkg := range pkgs {
			s.segToPkgs[seg] = appendUnique(s.segToPkgs[seg], pkg)
		}
	}
	for seg, methods := range other.methodReceivers {
		if s.methodReceivers[seg] == nil {
			s.methodReceivers[seg] = make(map[string][]string)
		}
		for method, recvs := range methods {
			for _, recv := range recvs {
				s.methodReceivers[seg][method] = appendUnique(s.methodReceivers[seg][method], recv)
			}
		}
	}
	if other.hasSignatures {
		s.hasSignatures = true
	}
	for seg, syms := range other.signatureSyms {
		if s.signatureSyms[seg] == nil {
			s.signatureSyms[seg] = make(map[string]bool)
		}
		for sym := range syms {
			s.signatureSyms[seg][sym] = true
		}
	}
}

// decodeSurfaceRaw 解析 schema_version: 2 对象或历史裸数组 api-surface 清单。
func decodeSurfaceRaw(raw []byte) ([]packageSurface, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var file struct {
			SchemaVersion int              `json:"schema_version"`
			Packages      []packageSurface `json:"packages"`
		}
		if err := json.Unmarshal(trimmed, &file); err != nil {
			return nil, err
		}
		return file.Packages, nil
	}
	var pkgs []packageSurface
	if err := json.Unmarshal(trimmed, &pkgs); err != nil {
		return nil, err
	}
	return pkgs, nil
}

func loadSurfaceBytes(raw []byte) (*surface, error) {
	pkgs, err := decodeSurfaceRaw(raw)
	if err != nil {
		return nil, err
	}
	s := newSurface()
	for _, p := range pkgs {
		s.add(p)
	}
	return s, nil
}

func loadSurface(path string) (*surface, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path 为 CLI 显式传入的 api-surface.json 路径
	if err != nil {
		return nil, fmt.Errorf("读取 %s: %w", path, err)
	}
	s, lerr := loadSurfaceBytes(raw)
	if lerr != nil {
		return nil, fmt.Errorf("解析 %s: %w", path, lerr)
	}
	return s, nil
}

// releaseCheck 表示按每个 Skill 声明的最低适用版本解析对应已发布 tag 的 api-surface。
// lookup 返回该版本 tag 的发布面、tag 名与是否存在（不存在时跳过历史发布面校验）。
type releaseCheck struct {
	lookup func(ver [3]int) (surface *surface, tag string, ok bool)
}

// loadReleaseSurface 通过 git show <tag>:<surface> 读取已发布 tag 的 api-surface（支持逗号多清单）。
func loadReleaseSurface(tag, surfacePaths string) (*surface, error) {
	s := newSurface()
	for _, path := range strings.Split(surfacePaths, ",") {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		cmd := exec.Command("git", "show", tag+":"+path) //nolint:gosec // tag/path 来自受控 CLI 参数与仓库配置
		raw, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("读取发布面 %s:%s 失败（需在含标签 %s 的 git 仓库根目录运行）: %w", tag, path, tag, err)
		}
		part, lerr := loadSurfaceBytes(raw)
		if lerr != nil {
			return nil, fmt.Errorf("解析发布面 %s:%s: %w", tag, path, lerr)
		}
		s.merge(part)
	}
	return s, nil
}

func (s *surface) knowsSegment(pkg string) bool {
	_, ok := s.segToPkgs[pkg]
	return ok
}

func (s *surface) hasValueSym(pkg, sym string) bool {
	for _, p := range s.segToPkgs[pkg] {
		if s.byPkg[p][sym] {
			if s.hasSignatures && !s.signatureSyms[pkg][sym] {
				return false
			}
			return true
		}
	}
	return false
}

func (s *surface) hasTypeMethod(pkg, typ, method string) bool {
	for _, p := range s.segToPkgs[pkg] {
		if !s.byPkg[p][typ] {
			continue
		}
		for _, recv := range s.methodReceivers[pkg][method] {
			base := strings.TrimPrefix(recv, "*")
			if i := strings.Index(base, "["); i >= 0 {
				base = base[:i]
			}
			if base == typ {
				if s.hasSignatures && !s.hasMethodSignature(pkg, typ, method) {
					return false
				}
				return true
			}
		}
	}
	return false
}

// hasMethodSignature 判断签名清单是否收录了指定类型方法的完整键（*Type.Method / Type.Method）。
func (s *surface) hasMethodSignature(pkg, typ, method string) bool {
	return s.signatureSyms[pkg]["*"+typ+"."+method] || s.signatureSyms[pkg][typ+"."+method]
}

// checkValueSym 判断 pkg.Symbol 是否存在；未知前缀（ctx/repo 等变量或标准库）直接放行。
func (s *surface) checkValueSym(pkg, sym string) (bool, string) {
	_, known := s.segToPkgs[pkg]
	if !known {
		return true, ""
	}
	for _, p := range s.segToPkgs[pkg] {
		if s.byPkg[p][sym] {
			if s.hasSignatures && !s.signatureSyms[pkg][sym] {
				return false, "api-surface.json 缺少签名条目"
			}
			return true, ""
		}
	}
	if recvs := s.methodReceivers[pkg][sym]; len(recvs) > 0 {
		return false, fmt.Sprintf("仅作为方法存在（接收者 %s），需通过实例调用", strings.Join(recvs, "、"))
	}
	return false, "api-surface.json 中不存在"
}

// checkTypeMethod 判断 pkg.Type.Method 是否存在。
func (s *surface) checkTypeMethod(pkg, typ, method string) (bool, string) {
	_, known := s.segToPkgs[pkg]
	if !known {
		return true, ""
	}
	typeOK := false
	for _, p := range s.segToPkgs[pkg] {
		if s.byPkg[p][typ] {
			typeOK = true
			break
		}
	}
	if !typeOK {
		return false, "类型在 api-surface.json 中不存在"
	}
	for _, recv := range s.methodReceivers[pkg][method] {
		base := strings.TrimPrefix(recv, "*")
		if i := strings.Index(base, "["); i >= 0 {
			base = base[:i]
		}
		if base == typ {
			if s.hasSignatures && !s.hasMethodSignature(pkg, typ, method) {
				return false, "api-surface.json 缺少签名条目"
			}
			return true, ""
		}
	}
	return false, fmt.Sprintf("方法不存在于类型 %s（接收者 %s）", typ, strings.Join(s.methodReceivers[pkg][method], "、"))
}

// check 扫描 skillsDir 下全部 SKILL.md，返回问题清单与统计。
func check(skillsDir, surfacePath, maxVersion string) (issues []string, refs, files int, err error) {
	return checkInternal(skillsDir, surfacePath, maxVersion, nil)
}

func checkInternal(skillsDir, surfacePath, maxVersion string, release *releaseCheck) (issues []string, refs, files int, err error) {
	s := newSurface()
	for _, path := range strings.Split(surfacePath, ",") {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		part, loadErr := loadSurface(path)
		if loadErr != nil {
			return nil, 0, 0, loadErr
		}
		s.merge(part)
	}
	maxMajor, maxMinor, maxPatch, hasMax := parseVersion(maxVersion)

	err = filepath.WalkDir(skillsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || d.Name() != "SKILL.md" {
			return nil
		}
		files++
		raw, err := os.ReadFile(path) //nolint:gosec // path 来自受控 skills 目录遍历
		if err != nil {
			return err
		}
		lines := strings.Split(string(raw), "\n")
		declared := false
		declaredVer := [3]int{}
		declaredOK := false
		for _, ln := range lines {
			if m := versionRe.FindStringSubmatch(ln); m != nil {
				major, _ := strconv.Atoi(m[1])
				minor, _ := strconv.Atoi(m[2])
				patch, _ := strconv.Atoi(m[3])
				declaredVer = [3]int{major, minor, patch}
				declaredOK = true
				break
			}
		}
		var releaseSurface *surface
		var releaseTag string
		releaseApplies := false
		if release != nil && declaredOK {
			if rs, rt, ok := release.lookup(declaredVer); ok && rs != nil {
				releaseSurface, releaseTag, releaseApplies = rs, rt, true
			}
		}
		requiredSections := []string{"模块用途", "正确 API", "常见反例", "参考"}
		sectionSeen := map[string]bool{}
		inFence, fenceLang, hasPackage, fenceStart := false, "", false, 0
		for i, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "```") {
				if !inFence {
					inFence = true
					fenceLang = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, "```")))
					hasPackage = false
					fenceStart = i + 1
					if fenceLang == "" {
						issues = append(issues, fmt.Sprintf("%s:%d: 代码块必须标注语言（说明用 ```text；可执行 Go 示例用 ```go 且含 package）", path, i+1))
					}
				} else {
					if fenceLang == "go" && !hasPackage {
						issues = append(issues, fmt.Sprintf("%s:%d: go 代码块须为完整可编译包（包含 package 声明）；说明性片段请标注 ```text", path, fenceStart))
					}
					inFence, fenceLang = false, ""
				}
			} else if inFence {
				if fenceLang == "go" && strings.HasPrefix(trimmed, "package ") {
					hasPackage = true
				}
			} else if strings.HasPrefix(trimmed, "## ") {
				heading := strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
				for _, req := range requiredSections {
					if heading == req || strings.HasPrefix(heading, req+"（") || strings.HasPrefix(heading, req+" ") {
						sectionSeen[req] = true
					}
				}
			}
			if m := versionRe.FindStringSubmatch(line); m != nil {
				declared = true
				if hasMax {
					major, _ := strconv.Atoi(m[1])
					minor, _ := strconv.Atoi(m[2])
					patch, _ := strconv.Atoi(m[3])
					// 只拒绝声明版本高于当前开发版本（声明更低版本是合法的：用于表达真实最低适用版本）。
					if versionLess([3]int{maxMajor, maxMinor, maxPatch}, [3]int{major, minor, patch}) {
						issues = append(issues, fmt.Sprintf("%s:%d: 声明适用版本 v%s.%s.%s 高于当前开发版本 v%d.%d.%d",
							path, i+1, m[1], m[2], m[3], maxMajor, maxMinor, maxPatch))
					}
				}
			}
			sanitized := line
			for _, q := range qualifiedRe.FindAllStringSubmatch(line, -1) {
				sanitized = strings.ReplaceAll(sanitized, q[0], "")
				refs++
				if ok, reason := s.checkTypeMethod(q[1], q[2], q[3]); !ok {
					issues = append(issues, fmt.Sprintf("%s:%d: 未定义符号 %s.%s.%s（%s）",
						path, i+1, q[1], q[2], q[3], reason))
				} else if releaseApplies && s.knowsSegment(q[1]) && !releaseSurface.hasTypeMethod(q[1], q[2], q[3]) {
					issues = append(issues, fmt.Sprintf("%s:%d: 符号 %s.%s.%s 在声明最低版本 v%d.%d.%d 的发布面（%s）中不存在；若为新增 API 请提升适用版本",
						path, i+1, q[1], q[2], q[3], declaredVer[0], declaredVer[1], declaredVer[2], releaseTag))
				}
			}
			for _, m := range tokenRe.FindAllStringSubmatch(sanitized, -1) {
				refs++
				if ok, reason := s.checkValueSym(m[1], m[2]); !ok {
					issues = append(issues, fmt.Sprintf("%s:%d: 未定义符号 %s.%s（%s）",
						path, i+1, m[1], m[2], reason))
				} else if releaseApplies && s.knowsSegment(m[1]) && !releaseSurface.hasValueSym(m[1], m[2]) {
					issues = append(issues, fmt.Sprintf("%s:%d: 符号 %s.%s 在声明最低版本 v%d.%d.%d 的发布面（%s）中不存在；若为新增 API 请提升适用版本",
						path, i+1, m[1], m[2], declaredVer[0], declaredVer[1], declaredVer[2], releaseTag))
				}
			}
		}
		if inFence {
			issues = append(issues, fmt.Sprintf("%s:%d: 代码块未闭合", path, fenceStart))
		}
		if !declared {
			issues = append(issues, fmt.Sprintf("%s: 缺少「适用版本：vX.Y.Z」声明", path))
		}
		for _, req := range requiredSections {
			if !sectionSeen[req] {
				issues = append(issues, fmt.Sprintf("%s: 缺少「## %s」章节", path, req))
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, 0, err
	}
	sort.Strings(issues)
	return issues, refs, files, nil
}

func versionLess(a, b [3]int) bool {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// parseVersion 解析 "v1.4.0"，返回 major/minor/patch 与是否成功。
func parseVersion(v string) (major, minor, patch int, ok bool) {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return 0, 0, 0, false
	}
	var err error
	if major, err = strconv.Atoi(parts[0]); err != nil {
		return 0, 0, 0, false
	}
	if minor, err = strconv.Atoi(parts[1]); err != nil {
		return 0, 0, 0, false
	}
	if len(parts) >= 3 {
		if patch, err = strconv.Atoi(parts[2]); err != nil {
			return 0, 0, 0, false
		}
	}
	return major, minor, patch, true
}

func main() {
	skills := flag.String("skills", ".agents/skills", "Skill 目录")
	surfacePath := flag.String("surface", "api-surface.json", "API 面清单（支持逗号分隔多个）")
	version := flag.String("version", "", "当前发布版本（如 v1.4.0；空则跳过版本下限校验）")
	releaseTag := flag.String("release-tag", "", "当前发布 tag（如 v2.1.2）：启用按每个 Skill 声明版本解析对应 tag 发布面的符号可达性校验")
	flag.Parse()

	var release *releaseCheck
	if tag := strings.TrimSpace(*releaseTag); tag != "" {
		if _, _, _, ok := parseVersion(tag); !ok {
			fmt.Fprintln(os.Stderr, "skillcheck: -release-tag 版本非法:", tag)
			os.Exit(1)
		}
		// 按每个 Skill 声明的最低适用版本解析其对应 tag 的发布面：
		// 缓存 tag → surface；tag 尚不存在（如开发期下一版本的声明）返回 ok=false 并跳过历史发布面校验。
		cache := map[[3]int]*surface{}
		missing := map[[3]int]bool{}
		release = &releaseCheck{lookup: func(ver [3]int) (*surface, string, bool) {
			if missing[ver] {
				return nil, "", false
			}
			if cached, ok := cache[ver]; ok {
				return cached, fmt.Sprintf("v%d.%d.%d", ver[0], ver[1], ver[2]), true
			}
			verTag := fmt.Sprintf("v%d.%d.%d", ver[0], ver[1], ver[2])
			relSurface, rerr := loadReleaseSurface(verTag, *surfacePath)
			if rerr != nil {
				missing[ver] = true
				return nil, "", false
			}
			cache[ver] = relSurface
			return relSurface, verTag, true
		}}
	}

	issues, refs, files, err := checkInternal(*skills, *surfacePath, *version, release)
	if err != nil {
		fmt.Fprintln(os.Stderr, "skillcheck:", err)
		os.Exit(1)
	}
	if len(issues) > 0 {
		for _, it := range issues {
			fmt.Fprintln(os.Stderr, "skillcheck:", it)
		}
		fmt.Fprintf(os.Stderr, "skillcheck: 失败（%d 个 Skill、%d 个符号引用，%d 个问题）\n", files, refs, len(issues))
		os.Exit(1)
	}
	fmt.Printf("skillcheck: 通过（%d 个 Skill、%d 个符号引用）\n", files, refs)
}
