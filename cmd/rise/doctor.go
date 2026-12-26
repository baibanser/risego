package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/database"
	goredis "github.com/redis/go-redis/v9"
)

// versionAtLeast 比较 go 版本（如 "1.27.0" ≥ "1.27"）。
func versionAtLeast(got, want string) error {
	g := parseVersion(got)
	w := parseVersion(want)
	for i := 0; i < len(w); i++ {
		gv, wv := 0, w[i]
		if i < len(g) {
			gv = g[i]
		}
		if gv > wv {
			return nil
		}
		if gv < wv {
			return fmt.Errorf("需要 ≥%s，实际 %s", want, got)
		}
	}
	return nil
}

func cmpVersion(got, want string) error {
	if got == want {
		return nil
	}
	g, ok := parseStrictSemver(got)
	if !ok {
		return fmt.Errorf("模板版本 %q 格式无效（期望 vMAJOR.MINOR.PATCH）", got)
	}
	w, ok := parseStrictSemver(want)
	if !ok {
		return fmt.Errorf("CLI 版本 %q 格式无效（期望 vMAJOR.MINOR.PATCH）", want)
	}
	if g[0] != w[0] || g[1] != w[1] {
		return fmt.Errorf("模板版本 %q 与 CLI %q 主/次版本不兼容（运行 rise new 重新对齐模板，或安装匹配的 rise CLI）", got, want)
	}
	if g[2] > w[2] {
		return fmt.Errorf("模板版本 %q 高于 CLI %q（请升级 rise CLI，或运行 rise new 重新对齐模板）", got, want)
	}
	return nil
}

// parseStrictSemver 解析 vMAJOR.MINOR.PATCH 版本。
func parseStrictSemver(s string) ([3]int, bool) {
	var out [3]int
	if !strings.HasPrefix(s, "v") {
		return out, false
	}
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		if p == "" {
			return out, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func parseVersion(s string) []int {
	var out []int
	for _, part := range strings.Split(s, ".") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

// minPGServerVersionNum PostgreSQL 最低支持版本 18（v2.0.1 起支持范围收窄为 PostgreSQL 18；PostgreSQL 16 不再属于支持矩阵）。
const minPGServerVersionNum = 180000

// pingDB 数据库连通性与版本检查（doctor）。
func pingDB(dsn string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		return err
	}
	defer pool.Close()
	db := database.New(pool)
	rows, err := db.Query(ctx, "SELECT current_setting('server_version_num')::int AS ver")
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return errors.New("PostgreSQL 版本查询无结果")
	}
	var ver int
	if err := rows.Scan(&ver); err != nil {
		return err
	}
	if ver < minPGServerVersionNum {
		return fmt.Errorf("PostgreSQL 版本 %d 低于最低支持 18（v2.0.1 起支持范围收窄为 PostgreSQL 18）", ver/10000)
	}
	return nil
}

// pingRedis 连通性（doctor）。
func pingRedis(addr string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client := goredis.NewClient(&goredis.Options{Addr: addr})
	defer func() { _ = client.Close() }()
	return client.Ping(ctx).Err()
}

// loadDotenv 读取 .env 为 map（KEY=VALUE；# 注释与空行跳过；值不打印）。
func loadDotenv() (map[string]string, error) {
	data, err := os.ReadFile(".env")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}

// securitySecretKeys doctor --security 检查的常见密钥键。
var securitySecretKeys = []string{"RISEGO_AUTH_SECRET", "RISEGO_JWT_SECRET", "RISEGO_DATABASE_PASSWORD"}

// doctor 安全扫描依赖的可替换入口（仅测试注入文件系统/读取错误；生产保持标准库实现）。
var (
	doctorWalk       = filepath.Walk
	doctorReadFile   = os.ReadFile
	doctorStat       = os.Stat
	doctorLoadDotenv = loadDotenv
)

// checkSecurity .env 权限与常见密钥长度（S07/S20 参考；值不打印）。
// 未配置的密钥不视为问题（必填性由 --config/应用侧校验）；
// Windows 无 POSIX 权限语义，跳过权限项。
func checkSecurity() error {
	fi, err := doctorStat(".env")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New(".env 不存在（从 .env.example 复制后重试）")
		}
		return fmt.Errorf("读取 .env 状态失败: %w", err)
	}
	var problems []string
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		problems = append(problems, fmt.Sprintf(".env 权限为 %o，建议 600（chmod 600 .env）", fi.Mode().Perm()))
	}
	env, err := doctorLoadDotenv()
	if err != nil {
		return fmt.Errorf("读取 .env 失败: %w", err)
	}
	for _, key := range securitySecretKeys {
		// OS 环境变量优先于 .env（与 config.LoadDotenv / config.Load 的覆盖顺序一致）。
		v := os.Getenv(key)
		if v == "" {
			v = env[key]
		}
		if v == "" {
			continue
		}
		if len(v) < auth.MinSecretLen {
			problems = append(problems, fmt.Sprintf("密钥 %s 强度不足：长度 %d < %d", key, len(v), auth.MinSecretLen))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// printEnvironment --environment 信息输出（Go/OS/arch 与 .env 键清单；
// 值不打印；不作为失败项——RequiredEnv 清单是应用注入的，doctor 无法获知，
// ADR-016 说明该定位）。
func printEnvironment(w interface{ Write([]byte) (int, error) }) {
	_, _ = fmt.Fprintf(w, "· Go: %s（%s/%s）\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	env, err := loadDotenv()
	if err != nil {
		_, _ = fmt.Fprintln(w, "· .env 不存在（键清单不可用）")
		return
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sortStringsDoctor(keys)
	for _, k := range keys {
		_, _ = fmt.Fprintf(w, "· env %s（已定义）\n", k)
	}
}

func sortStringsDoctor(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// databaseDSNFromEnv 统一读取数据库 DSN：应用 config.Load 使用 canonical
// RISEGO_DATABASE_DSN；手册示例/历史部署可能使用 RISEGO_DSN，作为兼容回退。
func databaseDSNFromEnv() string {
	if v := os.Getenv("RISEGO_DATABASE_DSN"); v != "" {
		return v
	}
	return os.Getenv("RISEGO_DSN")
}

// checkMigrations 迁移版本表健康检查（v1.4.0 E5，doctor --migrate）：
// rise_migrations 表存在 + 已应用行数/最近 batch 输出。
// 完整 per-migration 状态由应用侧 migrate:status 提供（doctor 拿不到
// 应用注入的 Migrations 清单，ADR-020 说明定位）。
func checkMigrations(w interface{ Write([]byte) (int, error) }) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	dsn := databaseDSNFromEnv()
	if dsn == "" {
		return errors.New("RISEGO_DATABASE_DSN/RISEGO_DSN 未设置")
	}
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		return err
	}
	defer pool.Close()
	db := database.New(pool)
	rows, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n, COALESCE(MAX(batch), 0) AS last_batch FROM "rise_migrations"`)
	if err != nil {
		return fmt.Errorf("版本表不存在或不可读（先运行 migrate）: %w", err)
	}
	if len(rows) == 0 {
		return errors.New("版本表查询无结果")
	}
	var n, lastBatch int64
	for _, v := range rows[0] {
		switch x := v.(type) {
		case int64:
			if n == 0 {
				n = x
			} else {
				lastBatch = x
			}
		case float64:
			if n == 0 {
				n = int64(x)
			} else {
				lastBatch = int64(x)
			}
		}
	}
	_, _ = fmt.Fprintf(w, "已应用迁移 %d 条（最近 batch %d）\n", n, lastBatch)
	return nil
}

// moduleRegistryImportRe 匹配 bootstrap/modules_gen.go 中生成的模块注册导入：
// mod_<module> "<modulePath>/app/<module>"。
var moduleRegistryImportRe = regexp.MustCompile(`(?m)^\s*mod_([a-z][a-z0-9_]*)\s+"[^"]*/app/([a-z][a-z0-9_]*)"\s*$`)

// checkModuleRegistry 校验 bootstrap/modules_gen.go 与 app/<module>/module.go 的一致性
// （RG20-038/ADR-079）：双向检查未登记模块与缺失/未调用注册的模块。
func checkModuleRegistry() error {
	raw, err := os.ReadFile(filepath.Join("bootstrap", "modules_gen.go"))
	if os.IsNotExist(err) {
		return nil // 非生成式项目不检查
	}
	if err != nil {
		return fmt.Errorf("读取 bootstrap/modules_gen.go 失败: %w", err)
	}
	onDisk := map[string]bool{}
	if entries, err := os.ReadDir("app"); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := e.Name()
			if _, err := os.Stat(filepath.Join("app", dir, "module.go")); err == nil {
				onDisk[dir] = true
			}
		}
	}
	text := string(raw)
	registered := map[string]bool{}
	var problems []string
	for _, m := range moduleRegistryImportRe.FindAllStringSubmatch(text, -1) {
		alias, dir := m[1], m[2]
		if alias != dir {
			problems = append(problems, fmt.Sprintf("bootstrap/modules_gen.go 模块别名 mod_%s 与目录 app/%s 不一致", alias, dir))
		}
		registered[dir] = true
		if _, ok := onDisk[dir]; !ok {
			problems = append(problems, fmt.Sprintf("bootstrap/modules_gen.go 已登记模块 %s 但缺少 app/%s/module.go", dir, dir))
		}
		if !strings.Contains(text, fmt.Sprintf("mod_%s.Register(g, db, auth)", dir)) {
			problems = append(problems, fmt.Sprintf("bootstrap/modules_gen.go 已导入模块 %s 但缺少 mod_%s.Register(g, db, auth) 调用", dir, dir))
		}
	}
	dirs := make([]string, 0, len(onDisk))
	for dir := range onDisk {
		dirs = append(dirs, dir)
	}
	sortStringsDoctor(dirs)
	for _, dir := range dirs {
		if !registered[dir] {
			problems = append(problems, fmt.Sprintf("app/%s/module.go 存在但 bootstrap/modules_gen.go 未登记该模块", dir))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// doctorSecurityIgnoredDirs 安全扫描允许跳过的目录（集中定义，仅供 VCS/第三方/运行时数据目录忽略）。
var doctorSecurityIgnoredDirs = map[string]bool{
	".git":         true,
	"vendor":       true,
	"node_modules": true,
	"storage":      true,
}

func shouldIgnoreSecurityDir(name string) bool {
	return doctorSecurityIgnoredDirs[name]
}

// checkAuthNoneRoutes 扫描显式 --auth=none 生成的路由标记（RG20-038/ADR-079）：
// 仅限本地学习/原型，doctor --security 必须检出并告警（不提供运行时跳过认证的魔法）。
func checkAuthNoneRoutes() error {
	var hits []string
	err := doctorWalk(".", func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("遍历 %s 失败: %w", filepath.ToSlash(path), walkErr)
		}
		if info == nil {
			return fmt.Errorf("遍历 %s 缺少文件信息", filepath.ToSlash(path))
		}
		if info.IsDir() {
			if path != "." && shouldIgnoreSecurityDir(info.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		raw, err := doctorReadFile(path) //nolint:gosec // path 来自当前项目目录 filepath.Walk 且仅扫描 .go 文件
		if err != nil {
			return fmt.Errorf("读取路由文件 %s 失败: %w", filepath.ToSlash(path), err)
		}
		if strings.Contains(string(raw), "//rise:auth=none") {
			hits = append(hits, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(hits) == 0 {
		return nil
	}
	sortStringsDoctor(hits)
	return fmt.Errorf("检测到 --auth=none 路由（//rise:auth=none 仅限本地学习/原型，禁止生产使用）：%s", strings.Join(hits, ", "))
}
