package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/internal/testpg"
)

// ---- 纯函数（此前零覆盖）----

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		got, want string
		ok        bool
	}{
		{"1.27.5", "1.27", true},
		{"1.27", "1.27", true},
		{"1.26.2", "1.27", false},
		{"1.28", "1.27", true},
		{"bad", "1.27", false}, // 既有语义：parseVersion 短路 → 视为低于目标
	}
	for _, tc := range cases {
		err := versionAtLeast(tc.got, tc.want)
		if tc.ok && err != nil {
			t.Fatalf("%s >= %s 不应报错: %v", tc.got, tc.want, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("%s < %s 应报错", tc.got, tc.want)
		}
	}
	// 无法解析的版本 → 报错（既有 parseVersion 短路语义）
	if err := versionAtLeast("bad", "1.27"); err == nil {
		t.Fatal("无法解析的版本应报错")
	}
}

// writeRisegoVersion 写入与 CLI 一致的版本标记（doctor 模板版本检查通过）。
func writeRisegoVersion(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(".risego-version", []byte(Version), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCmpVersion(t *testing.T) {
	cases := []struct {
		got, want string
		ok        bool
	}{
		{"v1.3.4", "v1.3.4", true},
		{"v1.3.3", "v1.3.4", true}, // 同 major.minor，旧项目 patch 可用新 CLI
		{"v2.0.0", "v2.0.1", true}, // v2.0.0 项目升级到 v2.0.1 CLI 不因模板检查失败
		{"v2.0.1", "v2.0.2", true}, // v2.0.1 项目升级到 v2.0.2 CLI 不因模板检查失败
		{"v1.3.5", "v1.3.4", false},
		{"v1.4.0", "v1.3.4", false},
		{"v2.0.0", "v1.3.4", false},
		{"", "v1.3.4", false},
		{"bad", "v1.3.4", false},
		{"v1.3", "v1.3.4", false},
	}
	for _, tc := range cases {
		err := cmpVersion(tc.got, tc.want)
		if tc.ok && err != nil {
			t.Fatalf("cmpVersion(%q,%q) 不应报错: %v", tc.got, tc.want, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("cmpVersion(%q,%q) 应报错", tc.got, tc.want)
		}
	}
}

// ---- doctor 子命令分支 ----

func runDoctor(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := doctorCmd()
	cmd.SetArgs(args)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err := cmd.Execute()
	return out.String(), err
}

// TestDoctorDefaults 无 flag：基础检查（Go/模板版本），DB/Redis 无 env 走跳过。
func TestDoctorDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	out, err := runDoctor(t, "doctor")
	if err != nil {
		t.Fatalf("默认 doctor 应通过（跳过路径）: %v\n%s", err, out)
	}
	if !strings.Contains(out, "PostgreSQL") || !strings.Contains(out, "跳过") {
		t.Fatalf("应输出跳过信息: %s", out)
	}
}

// v1.7.9：databaseDSNFromEnv 优先 canonical RISEGO_DATABASE_DSN，兼容回退 RISEGO_DSN。
func TestDatabaseDSNFromEnvPrecedence(t *testing.T) {
	t.Setenv("RISEGO_DATABASE_DSN", "postgres://canonical/db")
	t.Setenv("RISEGO_DSN", "postgres://legacy/db")
	if got := databaseDSNFromEnv(); got != "postgres://canonical/db" {
		t.Fatalf("应优先 RISEGO_DATABASE_DSN，得到 %q", got)
	}
	t.Setenv("RISEGO_DATABASE_DSN", "")
	if got := databaseDSNFromEnv(); got != "postgres://legacy/db" {
		t.Fatalf("应回退 RISEGO_DSN，得到 %q", got)
	}
	t.Setenv("RISEGO_DSN", "")
	if got := databaseDSNFromEnv(); got != "" {
		t.Fatalf("均未设置应返回空，得到 %q", got)
	}
}

// TestDoctorDatabaseFlagRequiresDSN --database 强制执行：无 DSN 即失败。
func TestDoctorDatabaseFlagRequiresDSN(t *testing.T) {
	t.Setenv("RISEGO_DSN", "")
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	out, err := runDoctor(t, "doctor", "--database")
	if err == nil || !strings.Contains(out, "RISEGO_DSN 未设置") {
		t.Fatalf("--database 无 DSN 应失败: %v\n%s", err, out)
	}
}

// TestDoctorConfigFlag --config：七件套 + 坏 yaml 检出。
func TestDoctorConfigFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	// 无 config 目录 → config.Check 报缺失
	if _, err := runDoctor(t, "doctor", "--config"); err == nil {
		t.Fatal("无配置目录应失败")
	}
	// 补齐七件套（其中 database.yaml 语法错误）→ 检出
	if err := os.MkdirAll("config", 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"app", "database", "cache", "queue", "log", "session", "auth"}
	for _, n := range names {
		content := "# 占位\n"
		if n == "database" {
			content = "dsn: [broken\n"
		}
		if err := os.WriteFile(filepath.Join("config", n+".yaml"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runDoctor(t, "doctor", "--config")
	if err == nil || !strings.Contains(out, "database") {
		t.Fatalf("坏 yaml 应检出: %v\n%s", err, out)
	}
	// 修好 database.yaml 后应通过并提示仅语法/存在性校验，不代表 typed 校验。
	if err := os.WriteFile(filepath.Join("config", "database.yaml"), []byte("# ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = runDoctor(t, "doctor", "--config")
	if err != nil || !strings.Contains(out, "已按内置模板结构严格校验") {
		t.Fatalf("doctor --config 通过时应提示已知字段严格校验边界: %v\n%s", err, out)
	}
	// 未知字段应被拒绝（KnownFields(true)）
	if err := os.WriteFile(filepath.Join("config", "log.yaml"), []byte("format: json\nunknown_key: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err = runDoctor(t, "doctor", "--config"); err == nil || !strings.Contains(out, "unknown_key") {
		t.Fatalf("未知配置字段应检出: %v\n%s", err, out)
	}
	// 非法枚举值应被拒绝
	if err := os.WriteFile(filepath.Join("config", "log.yaml"), []byte("format: xml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err = runDoctor(t, "doctor", "--config"); err == nil || !strings.Contains(out, "log.yaml") {
		t.Fatalf("非法日志格式应检出: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join("config", "log.yaml"), []byte("format: json\nlevel: debug\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err = runDoctor(t, "doctor", "--config"); err != nil {
		t.Fatalf("合法 log.yaml 应通过: %v\n%s", err, out)
	}
}

// TestDoctorSecurityFlag --security：.env 权限与弱密钥检出。
func TestDoctorSecurityFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	// 无 .env → 失败
	if _, err := runDoctor(t, "doctor", "--security"); err == nil {
		t.Fatal("无 .env 应失败")
	}
	// 弱密钥（0644 + 短 secret）→ 检出权限与强度
	weak := "RISEGO_AUTH_SECRET=short\n"
	if err := os.WriteFile(".env", []byte(weak), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runDoctor(t, "doctor", "--security")
	if err == nil || !strings.Contains(out, "600") || !strings.Contains(out, "强度不足") {
		t.Fatalf("弱密钥与权限应检出: %v\n%s", err, out)
	}
	// 合规（0600 + 足够长）→ 通过（os.WriteFile 不改已存在文件权限，先删）
	good := "RISEGO_AUTH_SECRET=" + strings.Repeat("a", auth.MinSecretLen) + "\n"
	if err := os.Remove(".env"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env", []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = runDoctor(t, "doctor", "--security")
	if err != nil {
		t.Fatalf("合规 .env 应通过: %v\n%s", err, out)
	}
}

// TestDoctorEnvironmentFlag --environment：信息输出，不作为失败项。
func TestDoctorEnvironmentFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	if err := os.WriteFile(".env", []byte("APP_NAME=blog\n# 注释\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runDoctor(t, "doctor", "--environment")
	if err != nil {
		t.Fatalf("--environment 不应失败: %v", err)
	}
	if !strings.Contains(out, "Go:") || !strings.Contains(out, "APP_NAME") {
		t.Fatalf("应输出 Go/OS 与 .env 键清单: %s", out)
	}
	if strings.Contains(out, "blog") {
		t.Fatal("值不得打印")
	}
}

// TestFirstProblem firstProblem 助手。
func TestFirstProblem(t *testing.T) {
	if firstProblem(nil) != nil {
		t.Fatal("空清单应为 nil")
	}
	if err := firstProblem([]string{"a", "b"}); err == nil || !strings.Contains(err.Error(), "a; b") {
		t.Fatalf("清单应拼接: %v", err)
	}
	// errors 引用保持包内一致性（占位使用）
	_ = errors.New
}

// ---- v1.4.0 E5：doctor --migrate ----

func TestDoctorMigrateFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	// 无 DSN → 失败（失败详情在 out——cobra RunE 错误只有汇总行）
	t.Setenv("RISEGO_DSN", "")
	out, err := runDoctor(t, "doctor", "--migrate")
	if err == nil || !strings.Contains(out, "RISEGO_DSN 未设置") {
		t.Fatalf("无 DSN 应失败: %v\n%s", err, out)
	}
	// 有 DSN 但连不上 → 失败（本地无 PG）
	t.Setenv("RISEGO_DSN", "postgres://nobody:nothing@127.0.0.1:1/none?sslmode=disable")
	_, err = runDoctor(t, "doctor", "--migrate")
	if err == nil {
		t.Fatal("不可达 DSN 应失败")
	}
}

// TestPingDBPGVersion：真实 PostgreSQL 可用时 pingDB 通过版本门槛检查（支持范围 PostgreSQL 18）。
func TestPingDBPGVersion(t *testing.T) {
	if minPGServerVersionNum != 180000 {
		t.Fatalf("doctor PostgreSQL 最低支持版本应为 18，实际 %d", minPGServerVersionNum)
	}
	dsn := testpg.DSN(t)
	if err := pingDB(dsn); err != nil {
		t.Fatalf("pingDB 应接受支持版本 PostgreSQL: %v", err)
	}
}

// RG20-038：doctor 校验 bootstrap/modules_gen.go 与 app/<module>/module.go 一致性。
func TestDoctorModuleRegistryConsistency(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	if err := os.MkdirAll(filepath.Join("app", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("app", "api", "module.go"), []byte("package api\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// modules_gen 未登记 -> 检出
	if err := os.MkdirAll("bootstrap", 0o755); err != nil {
		t.Fatal(err)
	}
	base := "package bootstrap\n\n// <rise:module-imports>\n// </rise:module-imports>\n\nfunc registerModules() {\n\t// <rise:modules>\n\t// </rise:modules>\n}\n"
	if err := os.WriteFile(filepath.Join("bootstrap", "modules_gen.go"), []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runDoctor(t, "doctor")
	if err == nil || !strings.Contains(out, "模块注册表") || !strings.Contains(out, "app/api/module.go") {
		t.Fatalf("未登记模块应被 doctor 检出: %v\n%s", err, out)
	}
	// 补齐导入与调用 -> 通过
	good := "package bootstrap\n\nimport (\n\tmod_api \"example.com/app/app/api\"\n)\n\n// <rise:module-imports>\n// </rise:module-imports>\n\nfunc registerModules() {\n\t// <rise:modules>\n\tmod_api.Register(g, db, auth)\n\t// </rise:modules>\n}\n"
	if err := os.WriteFile(filepath.Join("bootstrap", "modules_gen.go"), []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runDoctor(t, "doctor"); err != nil {
		t.Fatalf("一致注册表应通过: %v\n%s", err, out)
	}
	// 已导入缺调用 -> 检出
	noCall := strings.Replace(good, "mod_api.Register(g, db, auth)", "", 1)
	if err := os.WriteFile(filepath.Join("bootstrap", "modules_gen.go"), []byte(noCall), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runDoctor(t, "doctor"); err == nil || !strings.Contains(out, "缺少 mod_api.Register(g, db, auth)") {
		t.Fatalf("缺少模块调用应被检出: %v\n%s", err, out)
	}
	// 登记模块但缺 module.go -> 检出
	if err := os.WriteFile(filepath.Join("bootstrap", "modules_gen.go"), []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join("app", "api", "module.go")); err != nil {
		t.Fatal(err)
	}
	if out, err := runDoctor(t, "doctor"); err == nil || !strings.Contains(out, "缺少 app/api/module.go") {
		t.Fatalf("缺失 module.go 应被检出: %v\n%s", err, out)
	}
}

// RG20-038：doctor --security 检出 --auth=none 路由标记并告警。
func TestDoctorSecurityAuthNone(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	if err := os.WriteFile(".env", []byte("RISEGO_AUTH_SECRET="+strings.Repeat("a", auth.MinSecretLen)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	route := filepath.Join("app", "api", "routes", "order.go")
	if err := os.MkdirAll(filepath.Dir(route), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(route, []byte("//rise:auth=none\npackage routes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runDoctor(t, "doctor", "--security")
	if err == nil || !strings.Contains(out, "--auth=none") || !strings.Contains(out, "app/api/routes/order.go") {
		t.Fatalf("--auth=none 标记应被 --security 检出: %v\n%s", err, out)
	}
	if err := os.WriteFile(route, []byte("// Code generated by rise. DO NOT EDIT.\npackage routes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = runDoctor(t, "doctor", "--security")
	if err != nil {
		t.Fatalf("无 auth=none 标记应通过: %v\n%s", err, out)
	}
}
