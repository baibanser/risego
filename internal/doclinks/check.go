package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Issue 表示一处文档链接或仓库路径引用问题。
type Issue struct {
	File   string
	Line   int
	Target string
	Reason string
}

func (i Issue) Error() string {
	return fmt.Sprintf("%s:%d: %s: %s", i.File, i.Line, i.Reason, i.Target)
}

// historicalPathAllowlist 仅允许历史记录引用已移除模块或生成项目路径；新增失效路径不得加入。
var historicalPathAllowlist = map[string]string{
	"database/migrations/migrations.go":        "CHANGELOG 历史条目引用生成项目的迁移文件（非框架仓库路径）",
	"orm/sqlite_test.go":                       "CHANGELOG 历史条目引用已移除的 SQLite 驱动测试",
	"database/mysql/mysql_integration_test.go": "CHANGELOG/历史审计引用已移除的 MySQL 适配器测试",
	"migrate/mysql_integration_test.go":        "历史 ADR/审计引用已移除的 MySQL 迁移集成测试",
	"database/tx_sqlite_test.go":               "历史审计引用已移除的 SQLite 事务测试",
	"orm/mysql_integration_test.go":            "历史审计引用已移除的 MySQL ORM 测试",
	"database/coverage.md":                     "CHANGELOG 历史条目引用旧的数据库覆盖率文档",
	"config/database.yaml":                     "生成项目的数据库配置路径约定（模板为 internal/templates/starter*/config/*.yaml.tmpl）",
	"config/log.yaml":                          "生成项目的日志配置路径约定（模板为 internal/templates/starter*/config/*.yaml.tmpl）",
	"config/auth.yaml":                         "生成项目的认证配置路径约定（模板为 internal/templates/starter*/config/*.yaml.tmpl）",
	"config/billing.yaml":                      "示例/生成项目的模块配置路径约定",
	"config/orders.yaml":                       "示例/生成项目的模块配置路径约定",
	"config/view.yaml":                         "生成项目的视图配置路径约定（模板为 internal/templates/starter*/config/*.yaml.tmpl）",
	"view/engines/html":                        "模板设计文档明确说明不创建的多引擎目录占位",
	"view/home.html":                           "模板设计文档中的示例应用视图路径约定（非框架仓库文件）",
	"view/index/index.html":                    "模板设计文档中的示例应用视图路径约定（非框架仓库文件）",
	"view/admin/index.html":                    "模板设计文档中的示例应用视图路径约定（非框架仓库文件）",
}

var (
	inlineLinkRe   = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\n]+)\)`)
	refLinkRe      = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*(\S+)`)
	repoRefRe      = regexp.MustCompile(`(?:\.agents|\.github|docs|cmd|internal|scripts|examples|database|orm|queue|migrate|middleware|session|view|auth|cache|config|crypt|errs|event|form|idempotency|mail|metrics|paginate|plugin|schema|storage|tenant|validate|lifecycle|e2e_rise)[A-Za-z0-9_.\-/*\p{Han}]*`)
	headingRe      = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.+?)\s*#*\s*$`)
	externalScheme = []string{"http://", "https://", "mailto:", "tel:", "ftp://"}
	pathFileExts   = map[string]bool{".md": true, ".go": true, ".json": true, ".yml": true, ".yaml": true, ".sh": true, ".tmpl": true, ".txt": true, ".toml": true, ".sql": true, ".html": true, ".css": true, ".js": true}
)

type scanLine struct {
	no      int
	raw     string
	noCode  string
	inFence bool
}

// checkRepo 扫描仓库内纳入范围的 Markdown 文件，返回检查文件数与问题清单。
func checkRepo(root string) (int, []Issue, error) {
	root = filepath.Clean(root)
	rootDirs := map[string]bool{}
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, nil, fmt.Errorf("读取仓库根目录失败: %w", err)
	}
	rootFiles := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			rootDirs[e.Name()] = true
		} else {
			rootFiles[e.Name()] = true
		}
	}

	var files []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			name := d.Name()
			switch {
			case name == ".git" || name == "vendor" || name == "node_modules" || name == ".idea" ||
				name == ".workbuddy" || name == ".workbuddy-ai" || name == ".codebuddy":
				return filepath.SkipDir
			case rel == "docs/snapshots":
				// 历史版本文档快照冻结不再维护，不参与当前文档链接门禁。
				return filepath.SkipDir
			case strings.HasPrefix(name, ".") && name != ".agents" && name != ".github":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(rel, ".md") && inMarkdownScope(rel) {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return 0, nil, fmt.Errorf("遍历仓库失败: %w", err)
	}
	sort.Strings(files)

	checker := &repoChecker{root: root, rootDirs: rootDirs, rootFiles: rootFiles, anchorCache: map[string]map[string]bool{}}
	var issues []Issue
	for _, rel := range files {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))) //nolint:gosec // 仅读取仓库内枚举出的 Markdown 文件
		if err != nil {
			return 0, nil, fmt.Errorf("读取 %s 失败: %w", rel, err)
		}
		issues = append(issues, checker.checkFile(rel, string(raw))...)
	}
	return len(files), issues, nil
}

func inMarkdownScope(rel string) bool {
	if !strings.Contains(rel, "/") {
		return true // 仓库根级 README/AGENTS/CHANGELOG/CONTRIBUTING/SECURITY 等
	}
	for _, prefix := range []string{"docs/", "examples/", ".agents/skills/", ".github/"} {
		if strings.HasPrefix(rel, prefix) && !strings.HasPrefix(rel, "docs/snapshots/") {
			return true
		}
	}
	return false
}

type repoChecker struct {
	root        string
	rootDirs    map[string]bool
	rootFiles   map[string]bool
	anchorCache map[string]map[string]bool
}

func (c *repoChecker) checkFile(rel, content string) []Issue {
	lines := splitScanLines(content)
	anchors := c.anchorsFor(rel, lines)
	var issues []Issue
	seen := map[string]bool{}
	add := func(line int, target, reason string) {
		key := fmt.Sprintf("%d:%s:%s", line, target, reason)
		if seen[key] {
			return
		}
		seen[key] = true
		issues = append(issues, Issue{File: rel, Line: line, Target: target, Reason: reason})
	}

	for _, ln := range lines {
		if ln.inFence {
			continue
		}
		// Markdown 链接/引用定义。
		targets := inlineLinkRe.FindAllStringSubmatch(ln.noCode, -1)
		for _, m := range targets {
			c.checkMarkdownTarget(rel, ln.no, m[1], anchors, add)
		}
		if m := refLinkRe.FindStringSubmatch(ln.noCode); m != nil {
			c.checkMarkdownTarget(rel, ln.no, m[1], anchors, add)
		}
		// 正文与行内代码中的仓库路径引用（Markdown 链接目标已由链接检查负责）。
		pathLine := blankMarkdownLinkTargets(ln.raw)
		for _, loc := range repoRefRe.FindAllStringIndex(pathLine, -1) {
			start, end := loc[0], loc[1]
			if start > 0 && isPathContinuation(pathLine[start-1]) {
				continue
			}
			c.checkPathToken(rel, pathLine[start:end], ln.no, add)
		}
	}
	return issues
}

func splitScanLines(content string) []scanLine {
	rawLines := strings.Split(content, "\n")
	out := make([]scanLine, 0, len(rawLines))
	var fenceChar byte
	fenceLen := 0
	for i, raw := range rawLines {
		trimmed := strings.TrimLeft(raw, " \t")
		if fenceChar != 0 {
			if ch, n, ok := fenceMarker(trimmed); ok && ch == fenceChar && n >= fenceLen {
				fenceChar = 0
			}
			out = append(out, scanLine{no: i + 1, raw: raw, inFence: true})
			continue
		}
		if ch, n, ok := fenceMarker(trimmed); ok {
			fenceChar, fenceLen = ch, n
			out = append(out, scanLine{no: i + 1, raw: raw, inFence: true})
			continue
		}
		out = append(out, scanLine{no: i + 1, raw: raw, noCode: stripInlineCode(raw)})
	}
	return out
}

func fenceMarker(s string) (byte, int, bool) {
	if len(s) < 3 {
		return 0, 0, false
	}
	ch := s[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return ch, n, true
}

func stripInlineCode(line string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] == '`' {
			j++
		}
		run := line[i:j]
		if idx := strings.Index(line[j:], run); idx >= 0 {
			i = j + idx + len(run)
			continue
		}
		b.WriteString(run)
		i = j
	}
	return b.String()
}

func (c *repoChecker) anchorsFor(rel string, lines []scanLine) map[string]bool {
	if anchors, ok := c.anchorCache[rel]; ok {
		return anchors
	}
	anchors := map[string]bool{}
	counts := map[string]int{}
	for _, ln := range lines {
		if ln.inFence {
			continue
		}
		m := headingRe.FindStringSubmatch(ln.raw)
		if m == nil {
			continue
		}
		base := headingSlug(m[1])
		if base == "" {
			continue
		}
		n := counts[base]
		counts[base] = n + 1
		slug := base
		if n > 0 {
			slug = fmt.Sprintf("%s-%d", base, n)
		}
		anchors[slug] = true
	}
	c.anchorCache[rel] = anchors
	return anchors
}

func headingSlug(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte('-')
		}
	}
	return b.String()
}

func (c *repoChecker) checkMarkdownTarget(srcRel string, line int, rawTarget string, srcAnchors map[string]bool, add func(int, string, string)) {
	target := cleanLinkTarget(rawTarget)
	if target == "" {
		return
	}
	if hasExternalScheme(target) || strings.HasPrefix(target, "//") {
		return
	}
	if strings.Contains(target, "{{") || strings.Contains(target, "}}") {
		return // 模板占位链接属最小化忽略，数量由测试覆盖
	}
	pathPart, fragment := splitFragment(target)
	if pathPart == "" {
		if fragment != "" && !anchorExists(fragment, srcAnchors) {
			add(line, target, "标题锚点不存在")
		}
		return
	}
	decoded, err := url.PathUnescape(pathPart)
	if err != nil {
		add(line, target, "URL 编码路径无效")
		return
	}
	decoded = strings.ReplaceAll(decoded, "\\", "/")
	var rel string
	if strings.HasPrefix(decoded, "/") {
		rel = strings.TrimPrefix(decoded, "/")
	} else {
		rel = filepath.ToSlash(filepath.Join(filepath.Dir(srcRel), decoded))
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	if rel == ".." || strings.HasPrefix(rel, "../") {
		add(line, target, "链接指向仓库外")
		return
	}
	if rel == "." {
		rel = ""
	}
	ok, isDir := c.exactExists(rel)
	if !ok {
		add(line, target, "链接目标不存在")
		return
	}
	if fragment != "" && !isDir && strings.HasSuffix(strings.ToLower(rel), ".md") {
		targetAnchors := c.anchorsForRelative(rel)
		if !anchorExists(fragment, targetAnchors) {
			add(line, target, "标题锚点不存在")
		}
	}
}

func cleanLinkTarget(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "<") {
		if idx := strings.Index(s, ">"); idx > 0 {
			return strings.TrimSpace(s[1:idx])
		}
		return ""
	}
	if idx := strings.IndexAny(s, " \t"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func hasExternalScheme(s string) bool {
	lower := strings.ToLower(s)
	for _, p := range externalScheme {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}

func splitFragment(target string) (string, string) {
	pathPart, frag, ok := strings.Cut(target, "#")
	if !ok {
		frag = ""
	}
	if before, _, found := strings.Cut(pathPart, "?"); found {
		pathPart = before
	}
	return pathPart, frag
}

func anchorExists(fragment string, anchors map[string]bool) bool {
	frag, err := url.PathUnescape(strings.TrimPrefix(fragment, "#"))
	if err != nil {
		return false
	}
	frag = strings.ToLower(frag)
	return anchors[frag]
}

func (c *repoChecker) anchorsForRelative(rel string) map[string]bool {
	if anchors, ok := c.anchorCache[rel]; ok {
		return anchors
	}
	raw, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	return c.anchorsFor(rel, splitScanLines(string(raw)))
}

func (c *repoChecker) exactExists(rel string) (exists bool, isDir bool) {
	if rel == "" {
		return true, true
	}
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	cur := c.root
	for i, part := range parts {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return false, false
		}
		found := false
		for _, e := range entries {
			if e.Name() == part {
				found = true
				isDir = e.IsDir()
				break
			}
		}
		if !found {
			return false, false
		}
		cur = filepath.Join(cur, part)
		if i < len(parts)-1 && !isDir {
			return false, false
		}
	}
	return true, isDir
}

func isPathContinuation(b byte) bool {
	if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' {
		return true
	}
	switch b {
	case '_', '-', '.', '/', ':', '\\':
		return true
	}
	return false
}

// blankMarkdownLinkTargets 将 Markdown 链接/引用定义的目标替换为空格（长度不变，保持行内位置）。
func blankMarkdownLinkTargets(line string) string {
	b := []byte(line)
	blank := func(start, end int) {
		for i := start; i < end && i < len(b); i++ {
			b[i] = ' '
		}
	}
	for _, loc := range inlineLinkRe.FindAllStringSubmatchIndex(line, -1) {
		if len(loc) >= 4 && loc[2] >= 0 {
			blank(loc[2], loc[3])
		}
	}
	if loc := refLinkRe.FindStringSubmatchIndex(line); len(loc) >= 4 && loc[2] >= 0 {
		blank(loc[2], loc[3])
	}
	return string(b)
}

func (c *repoChecker) checkPathToken(srcRel, tok string, line int, add func(int, string, string)) {
	tok = strings.TrimRight(tok, ".,;:!?)]}'\"。；：，、")
	if tok == "" || strings.Contains(tok, "...") || strings.Contains(tok, "*") {
		return
	}
	if strings.HasPrefix(tok, "./") || strings.HasPrefix(tok, "../") || strings.Contains(tok, "://") {
		return
	}
	if !strings.Contains(tok, "/") {
		return
	}
	clean := strings.TrimSuffix(tok, "/")
	if clean == "" {
		return
	}
	last := clean
	if idx := strings.LastIndex(clean, "/"); idx >= 0 {
		last = clean[idx+1:]
	}
	wantDir := strings.HasSuffix(tok, "/")
	if !wantDir {
		if !pathFileExts[strings.ToLower(filepath.Ext(last))] {
			// 方法/类型记号（如 pkg.Type）与章节简写（docs/04）不作为仓库路径校验。
			return
		}
	}
	if _, ok := historicalPathAllowlist[clean]; ok {
		return
	}
	exists, isDir := c.exactExists(clean)
	if !exists {
		// 示例/生成项目文档中的相对路径按源文件目录再解析一次。
		if relCandidate := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(srcRel), clean))); relCandidate != clean && !strings.HasPrefix(relCandidate, "../") {
			exists, isDir = c.exactExists(relCandidate)
		}
	}
	if !exists {
		add(line, tok, "仓库路径不存在")
		return
	}
	if wantDir && !isDir {
		add(line, tok, "仓库目录路径不是目录")
	}
}
