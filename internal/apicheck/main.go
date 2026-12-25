// Command apicheck 使用 Go 官方兼容规则库 golang.org/x/exp/apidiff 对两个源码目录
// （基线 checkout 与当前工作区）的全部公开包做基于 go/types 的语义兼容性比较（ADR-095）。
//
// 与纯文本 JSON diff 互补/替代：能准确识别接口满足性、别名 vs 定义类型、泛型约束、
// 方法值/结构体字面量字段集合、跨包类型引用等破坏变更，不受文本格式或重名符号干扰。
//
// 用法：
//
//	go run ./internal/apicheck -base /tmp/risego-base -current .
package main

import (
	"flag"
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/baibanser/risego/v2/internal/compatgate"
	"golang.org/x/exp/apidiff"
	"golang.org/x/tools/go/packages"
)

func main() {
	baseDir := flag.String("base", "", "基线源码目录（含 go.mod，如 git archive 解包目录）")
	curDir := flag.String("current", ".", "当前源码目录")
	flag.Parse()
	if strings.TrimSpace(*baseDir) == "" {
		fmt.Fprintln(os.Stderr, "apicheck: 必须提供 -base 基线源码目录")
		os.Exit(2)
	}
	incompat, addedPkgs, err := checkModules(*baseDir, *curDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "apicheck: 加载/类型检查失败:", err)
		os.Exit(1)
	}
	sort.Strings(incompat)
	for _, m := range incompat {
		fmt.Println("✗", m)
	}
	fmt.Printf("apicheck: 不兼容变更 %d 项，新增公开包 %d 个\n", len(incompat), addedPkgs)
	if len(incompat) > 0 {
		adr, gateErr := compatgate.CheckBreakingAllowed(mustAbs(*curDir), mustAbs(*baseDir))
		if gateErr != nil {
			fmt.Fprintf(os.Stderr, "apicheck: 检出破坏性 API 变更且不满足严格新主版本放行条件：%v\n", gateErr)
			os.Exit(1)
		}
		fmt.Printf("apicheck BREAKING 放行：ADR=%s", adr)
		if raw, rerr := os.ReadFile(filepath.Join(*curDir, filepath.FromSlash(adr))); rerr == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				if strings.HasPrefix(line, "# ") {
					fmt.Printf("（%s）", strings.TrimSpace(strings.TrimPrefix(line, "# ")))
					break
				}
			}
		}
		fmt.Printf("（%d 项变更已记录）\n", len(incompat))
		fmt.Println("apicheck: 注意：门禁仅校验 ADR 存在且非 ADR-092；请人工确认该 ADR 为本次变更新增/更新并由 ADR CODEOWNERS 评审通过")
	}
}

func mustAbs(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	return abs
}

var skipTop = map[string]bool{
	"internal": true, "examples": true, "cmd": true, "docs": true,
	"scripts": true, "site": true, ".agents": true, ".github": true,
}

func isPublicRel(rel string) bool {
	rel = strings.Trim(rel, "./")
	if rel == "" || rel == "." {
		return true
	}
	parts := strings.Split(rel, "/")
	if skipTop[parts[0]] {
		return false
	}
	for _, seg := range parts {
		if seg == "internal" || strings.HasPrefix(seg, "doctest-tmp-") {
			return false
		}
	}
	return true
}

func loadPublicTypesModule(dir string) (*apidiff.Module, map[string]bool, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	cfg := &packages.Config{
		Dir:   abs,
		Mode:  packages.NeedName | packages.NeedTypes | packages.NeedDeps | packages.NeedImports | packages.NeedModule,
		Tests: false,
	}
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return nil, nil, err
	}
	modPath := ""
	for _, p := range pkgs {
		if p.Module != nil && p.Module.Main {
			modPath = p.Module.Path
			break
		}
	}
	if modPath == "" {
		return nil, nil, fmt.Errorf("%s 未识别到主 module（目录须为模块根）", abs)
	}
	var tpPkgs []*types.Package
	seen := map[string]bool{}
	byKey := map[string]bool{}
	var errs []string
	for _, p := range pkgs {
		for _, e := range p.Errors {
			errs = append(errs, e.Error())
		}
		rel, ok := relOf(modPath, p.PkgPath)
		if !ok || !isPublicRel(rel) || seen[p.PkgPath] {
			continue
		}
		seen[p.PkgPath] = true
		tpPkgs = append(tpPkgs, p.Types)
		byKey[rel] = true
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		return nil, nil, fmt.Errorf("包加载存在 %d 个错误（首个：%s）", len(errs), errs[0])
	}
	sort.Slice(tpPkgs, func(i, j int) bool { return tpPkgs[i].Path() < tpPkgs[j].Path() })
	return &apidiff.Module{Path: modPath, Packages: tpPkgs}, byKey, nil
}

func relOf(modPath, pkgPath string) (string, bool) {
	if pkgPath == modPath {
		return "", true
	}
	if strings.HasPrefix(pkgPath, modPath+"/") {
		return strings.TrimPrefix(pkgPath, modPath+"/"), true
	}
	return "", false
}

func checkModules(baseDir, curDir string) (incompat []string, addedPkgs int, err error) {
	oldMod, _, err := loadPublicTypesModule(baseDir)
	if err != nil {
		return nil, 0, fmt.Errorf("基线加载失败: %w", err)
	}
	newMod, _, err := loadPublicTypesModule(curDir)
	if err != nil {
		return nil, 0, fmt.Errorf("当前加载失败: %w", err)
	}
	report := apidiff.ModuleChanges(oldMod, newMod)
	for _, c := range report.Changes {
		if !c.Compatible {
			incompat = append(incompat, c.Message)
		} else if strings.HasPrefix(c.Message, "package ") && strings.HasSuffix(c.Message, ": added") {
			addedPkgs++
		}
	}
	return incompat, addedPkgs, nil
}
