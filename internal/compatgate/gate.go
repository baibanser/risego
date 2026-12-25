// Package compatgate 提供 API 兼容性门禁共享的 BREAKING 放行判定（ADR-095）。
//
// 设计原则（修复 ADR-092 §3 常驻仓库变量敞口）：
//  1. 放行判定的唯一事实源是模块路径主版本真实递增（如 go.mod 由 .../v2 变为 .../v3），
//     不再依赖 tag 字符串或 CI 是否处于 tag 事件——保证 major 分支在 PR 阶段即可受控放行。
//  2. CI 工作流不再读取仓库级 vars.API_SURFACE_* 常驻变量，仓库常驻变量无法注入豁免。
//  3. 必须显式设置 API_SURFACE_ALLOW_REMOVALS=1 并指向本分支 docs/adr/ 下新增的独立 ADR
//     （ADR-092 仅授权 v2.0.0，禁止复用）。v2.x minor/patch 由于模块路径主版本不变，数学上不可能放行。
package compatgate

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	modRe = regexp.MustCompile(`(?m)^module\s+(\S+)`)
	verRe = regexp.MustCompile(`/v(\d+)$`)
)

// ModuleMajor 读取 root/go.mod 的模块路径主版本（无 /vN 后缀时为 1），供 CI 脚本与门禁共用。
func ModuleMajor(root string) (int, string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // 受控仓库路径
	if err != nil {
		return 0, "", fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	m := modRe.FindSubmatch(raw)
	if m == nil {
		return 0, "", fmt.Errorf("go.mod 缺少 module 声明")
	}
	modPath := strings.Trim(string(m[1]), `"`)
	if vm := verRe.FindStringSubmatch(modPath); vm != nil {
		n, err := strconv.Atoi(vm[1])
		if err != nil {
			return 0, "", fmt.Errorf("模块路径 major 版本非法: %s", modPath)
		}
		return n, modPath, nil
	}
	return 1, modPath, nil
}

// CheckBreakingAllowed 校验 BREAKING 放行全部条件，返回用于审计输出的 ADR 相对路径。
// 条件：API_SURFACE_ALLOW_REMOVALS=1 + 当前模块路径主版本 > 基线主版本 + 有效非 ADR-092 ADR。
func CheckBreakingAllowed(root, baseRoot string) (string, error) {
	if os.Getenv("API_SURFACE_ALLOW_REMOVALS") != "1" {
		return "", fmt.Errorf("未设置 API_SURFACE_ALLOW_REMOVALS=1")
	}
	if strings.TrimSpace(baseRoot) == "" {
		return "", fmt.Errorf("缺少基线目录（baseRoot），无法核验模块主版本递增")
	}
	modMajor, modPath, err := ModuleMajor(root)
	if err != nil {
		return "", err
	}
	baseMajor, baseMod, err := ModuleMajor(baseRoot)
	if err != nil {
		return "", fmt.Errorf("读取基线 go.mod 失败: %w", err)
	}
	if modMajor <= baseMajor {
		return "", fmt.Errorf("模块路径主版本未递增（当前 %s major=%d，基线 %s major=%d），禁止在 minor/patch 放行 BREAKING",
			modPath, modMajor, baseMod, baseMajor)
	}

	adr := strings.TrimSpace(os.Getenv("API_SURFACE_BREAKING_ADR"))
	if adr == "" {
		return "", fmt.Errorf("缺少 API_SURFACE_BREAKING_ADR（须指向本次变更新增/更新的 docs/adr/ ADR 文件）")
	}
	if filepath.Base(adr) != adr || !strings.HasPrefix(adr, "ADR-") {
		return "", fmt.Errorf("API_SURFACE_BREAKING_ADR 非法（须为 ADR- 前缀的文件名或前缀，禁止路径穿越）: %q", adr)
	}
	if strings.HasPrefix(adr, "ADR-092") {
		return "", fmt.Errorf("ADR-092 仅为 v2.0.0 窗口裁决，禁止复用；新主版本须撰写新 ADR")
	}
	adrDir := filepath.Join(root, "docs", "adr")
	matches, err := filepath.Glob(filepath.Join(adrDir, adr+"*.md"))
	if err != nil {
		return "", err
	}
	if len(matches) == 0 && strings.HasSuffix(adr, ".md") {
		if st, serr := os.Stat(filepath.Join(adrDir, adr)); serr == nil && !st.IsDir() { //nolint:gosec // 已校验 basename
			matches = append(matches, filepath.Join(adrDir, adr))
		}
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("未找到 ADR 文件 docs/adr/%s*.md", adr)
	}
	rel, err := filepath.Rel(root, matches[0])
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}
