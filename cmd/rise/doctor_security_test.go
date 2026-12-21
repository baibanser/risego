package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func restoreDoctorSeams(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		doctorWalk = filepath.Walk
		doctorReadFile = os.ReadFile
		doctorStat = os.Stat
		doctorLoadDotenv = loadDotenv
	})
}

func writeDoctorProjectFile(t *testing.T, rel, content string, perm os.FileMode) {
	t.Helper()
	path := filepath.Join(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

// RG201-P1-001：正常扫描、auth=none 检出与集中忽略规则。
func TestSecurityScannerRulesAndDetection(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRisegoVersion(t)
	restoreDoctorSeams(t)

	for _, dir := range []string{".git", "vendor", "node_modules", "storage"} {
		if !shouldIgnoreSecurityDir(dir) {
			t.Fatalf("忽略规则缺少目录 %q", dir)
		}
	}
	if shouldIgnoreSecurityDir("app") || shouldIgnoreSecurityDir("routes") {
		t.Fatal("普通源码目录不得被忽略")
	}

	writeDoctorProjectFile(t, filepath.Join("app", "api", "routes", "order.go"), "package routes\n", 0o644)
	writeDoctorProjectFile(t, filepath.Join("app", "api", "routes", "notes.txt"), "//rise:auth=none\n", 0o644)
	if err := checkAuthNoneRoutes(); err != nil {
		t.Fatalf("正常目录应通过: %v", err)
	}

	writeDoctorProjectFile(t, filepath.Join("app", "api", "routes", "order.go"), "//rise:auth=none\npackage routes\n", 0o644)
	if err := checkAuthNoneRoutes(); err == nil || !strings.Contains(err.Error(), "app/api/routes/order.go") {
		t.Fatalf("应检出并报告 auth=none 文件路径: %v", err)
	}

	if err := os.Remove(filepath.Join("app", "api", "routes", "order.go")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".git", "vendor", "node_modules", "storage"} {
		writeDoctorProjectFile(t, filepath.Join(dir, "ignored.go"), "//rise:auth=none\npackage ignored\n", 0o644)
	}
	if err := checkAuthNoneRoutes(); err != nil {
		t.Fatalf("忽略目录中的标记不应被报告: %v", err)
	}
}

// RG201-P1-001：遍历错误、读取错误与前序正常后续失败均须显式失败。
func TestSecurityScannerErrorsAreNotSilent(t *testing.T) {
	t.Chdir(t.TempDir())
	restoreDoctorSeams(t)
	writeDoctorProjectFile(t, "a.go", "package app\n", 0o644)
	writeDoctorProjectFile(t, "b.go", "package app\n", 0o644)

	walkErr := errors.New("permission denied")
	doctorWalk = func(root string, fn filepath.WalkFunc) error {
		return fn("b.go", nil, walkErr)
	}
	if err := checkAuthNoneRoutes(); err == nil || !strings.Contains(err.Error(), "b.go") || !errors.Is(err, walkErr) {
		t.Fatalf("遍历错误应包含路径与底层原因: %v", err)
	}

	doctorWalk = filepath.Walk
	readErr := errors.New("read boom")
	doctorReadFile = func(path string) ([]byte, error) {
		if strings.HasSuffix(filepath.ToSlash(path), "b.go") {
			return nil, readErr
		}
		return []byte("package app\n"), nil
	}
	if err := checkAuthNoneRoutes(); err == nil || !strings.Contains(err.Error(), "b.go") || !errors.Is(err, readErr) {
		t.Fatalf("后续文件读取失败应包含路径与底层原因: %v", err)
	}

	// 通过 CLI 路径确认扫描未完成时返回失败状态。
	doctorWalk = filepath.Walk
	doctorReadFile = os.ReadFile
	writeDoctorProjectFile(t, ".env", "APP_NAME=test\n", 0o600)
	doctorReadFile = func(path string) ([]byte, error) {
		if strings.HasSuffix(filepath.ToSlash(path), "b.go") {
			return nil, readErr
		}
		return os.ReadFile(path)
	}
	out, err := runDoctor(t, "doctor", "--security")
	if err == nil || !strings.Contains(out, "b.go") || !strings.Contains(out, "read boom") {
		t.Fatalf("CLI --security 应在扫描失败时返回非成功并输出诊断: %v\n%s", err, out)
	}
}

// RG201-P1-001：.env 存在但读取失败时 checkSecurity 不得静默跳过密钥检查。
func TestCheckSecurityDotenvReadErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	restoreDoctorSeams(t)
	writeDoctorProjectFile(t, ".env", "APP_NAME=test\n", 0o600)

	readErr := fmt.Errorf("open .env: %w", os.ErrPermission)
	doctorLoadDotenv = func() (map[string]string, error) {
		return nil, readErr
	}
	if err := checkSecurity(); err == nil || !strings.Contains(err.Error(), ".env") || !errors.Is(err, readErr) {
		t.Fatalf(".env 读取失败应包含路径与底层原因: %v", err)
	}

	doctorLoadDotenv = loadDotenv
	doctorStat = func(name string) (os.FileInfo, error) {
		return nil, fmt.Errorf("stat .env: %w", os.ErrPermission)
	}
	if err := checkSecurity(); err == nil || !strings.Contains(err.Error(), ".env") || !errors.Is(err, os.ErrPermission) {
		t.Fatalf(".env stat 非不存在错误应显式失败: %v", err)
	}
}
