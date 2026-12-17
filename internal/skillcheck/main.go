// Command skillcheck 校验 .agents/skills 与 api-surface.json 的一致性
// （ADR-021 生态项）：Skill 中引用的包限定公开符号必须真实存在，
// 且声明的最低适用版本不得低于当前发布版本——防止生成过期的 AI 指引。
//
// 用法：
//
//	go run ./internal/skillcheck -skills .agents/skills -surface api-surface.json \
//	    -version "$(git describe --tags --abbrev=0)"
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// packageSurface api-surface.json 的单包条目（字段缺省为空）。
type packageSurface struct {
	Package string   `json:"package"`
	Types   []string `json:"types"`
	Funcs   []string `json:"funcs"`
	Consts  []string `json:"consts"`
	Vars    []string `json:"vars"`
	Methods []string `json:"methods"`
}

// tokenRe 包限定符号：pkg.Symbol（Symbol 首字母大写）。
var tokenRe = regexp.MustCompile(`\b([a-z][a-z0-9]*)\.([A-Z][A-Za-z0-9]*)`)

// versionRe 声明的最低适用版本：适用版本：v1.4.0+
var versionRe = regexp.MustCompile(`适用版本：\s*v(\d+)\.(\d+)\.(\d+)`)

// surface 已加载的 API 面索引。
type surface struct {
	// byPkg 包名（完整路径）→ 符号名集合。
	byPkg map[string]map[string]bool
	// segToPkgs 包名末段（如 database）→ 完整包名列表。
	segToPkgs map[string][]string
	// methodSyms 包末段 → 仅方法名集合（识别 pkg.Method() 误用）。
	methodSyms map[string]map[string]bool
}

func loadSurface(path string) (*surface, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path 为 CLI 显式传入的 api-surface.json 路径
	if err != nil {
		return nil, fmt.Errorf("读取 %s: %w", path, err)
	}
	var pkgs []packageSurface
	if err := json.Unmarshal(raw, &pkgs); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", path, err)
	}
	s := &surface{byPkg: make(map[string]map[string]bool), segToPkgs: make(map[string][]string), methodSyms: make(map[string]map[string]bool)}
	for _, p := range pkgs {
		syms := make(map[string]bool)
		for _, list := range [][]string{p.Types, p.Funcs, p.Consts, p.Vars} {
			for _, sym := range list {
				syms[sym] = true
			}
		}
		s.byPkg[p.Package] = syms
		seg := p.Package
		if i := strings.LastIndex(seg, "/"); i >= 0 {
			seg = seg[i+1:]
		}
		s.segToPkgs[seg] = append(s.segToPkgs[seg], p.Package)
		if s.methodSyms[seg] == nil {
			s.methodSyms[seg] = make(map[string]bool)
		}
		for _, sym := range p.Methods {
			if i := strings.LastIndex(sym, "."); i >= 0 {
				sym = sym[i+1:]
			}
			s.methodSyms[seg][sym] = true
		}
	}
	return s, nil
}

// has 判断 pkg.Symbol 是否存在（同末段多包时任一命中即可）。
func (s *surface) hasValueSym(pkg, sym string) bool {
	anyKnown := false
	for _, p := range s.segToPkgs[pkg] {
		anyKnown = true
		if s.byPkg[p][sym] {
			return true
		}
	}
	return !anyKnown
}

func (s *surface) has(pkg, sym string) bool {
	pkgs, known := s.segToPkgs[pkg]
	if !known {
		return true // 非框架包前缀（ctx/repo/db 等变量或标准库）不校验
	}
	if _, isPkg := s.segToPkgs[pkg]; isPkg && !s.hasValueSym(pkg, sym) && s.methodSyms[pkg][sym] {
		return false // pkg.Symbol()：Symbol 仅存在为类型方法，需实例调用
	}
	for _, p := range pkgs {
		if s.byPkg[p][sym] {
			return true
		}
	}
	return false
}

// check 扫描 skillsDir 下全部 SKILL.md，返回问题清单与统计。
func check(skillsDir, surfacePath, maxVersion string) (issues []string, refs, files int, err error) {
	s, err := loadSurface(surfacePath)
	if err != nil {
		return nil, 0, 0, err
	}
	maxMajor, maxMinor, hasMax := parseVersion(maxVersion)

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
		for i, line := range lines {
			if m := versionRe.FindStringSubmatch(line); m != nil {
				declared = true
				if hasMax {
					major, _ := strconv.Atoi(m[1])
					minor, _ := strconv.Atoi(m[2])
					if major < maxMajor || (major == maxMajor && minor < maxMinor) {
						issues = append(issues, fmt.Sprintf("%s:%d: 声明适用版本 v%s.%s.%s 低于当前发布 v%d.%d",
							path, i+1, m[1], m[2], m[3], maxMajor, maxMinor))
					}
				}
			}
			for _, m := range tokenRe.FindAllStringSubmatch(line, -1) {
				refs++
				if !s.has(m[1], m[2]) {
					issues = append(issues, fmt.Sprintf("%s:%d: 未定义符号 %s.%s（api-surface.json 中不存在）",
						path, i+1, m[1], m[2]))
				}
			}
		}
		if !declared {
			issues = append(issues, fmt.Sprintf("%s: 缺少「适用版本：vX.Y.Z」声明", path))
		}
		return nil
	})
	if err != nil {
		return nil, 0, 0, err
	}
	sort.Strings(issues)
	return issues, refs, files, nil
}

// parseVersion 解析 "v1.4.0"，返回 major/minor 与是否成功。
func parseVersion(v string) (major, minor int, ok bool) {
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	minor, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}

func main() {
	skills := flag.String("skills", ".agents/skills", "Skill 目录")
	surfacePath := flag.String("surface", "api-surface.json", "API 面清单")
	version := flag.String("version", "", "当前发布版本（如 v1.4.0；空则跳过版本下限校验）")
	flag.Parse()

	issues, refs, files, err := check(*skills, *surfacePath, *version)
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
