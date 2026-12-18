package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/auth"
	"github.com/baibanser/risego/database"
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
	return fmt.Errorf("模板版本 %q 与 CLI %q 不一致（运行 rise new 重新对齐）", got, want)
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

// minPGServerVersionNum PostgreSQL 最低支持版本 16（16/18 为验证矩阵）。
const minPGServerVersionNum = 160000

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
		return fmt.Errorf("PostgreSQL 版本 %d 低于最低支持 16（支持矩阵 16/18）", ver/10000)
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

// checkSecurity .env 权限与常见密钥长度（S07/S20 参考；值不打印）。
// 未配置的密钥不视为问题（必填性由 --config/应用侧校验）；
// Windows 无 POSIX 权限语义，跳过权限项。
func checkSecurity() error {
	fi, err := os.Stat(".env")
	if err != nil {
		return errors.New(".env 不存在（从 .env.example 复制后重试）")
	}
	var problems []string
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		problems = append(problems, fmt.Sprintf(".env 权限为 %o，建议 600（chmod 600 .env）", fi.Mode().Perm()))
	}
	env, _ := loadDotenv()
	for _, key := range securitySecretKeys {
		v, ok := env[key]
		if !ok {
			v = os.Getenv(key)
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
