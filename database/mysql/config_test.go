package mysql

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/errs"
	mysqldriver "github.com/go-sql-driver/mysql"
)

// v1.7.5：MySQL 驱动错误映射为规范 db.* 错误。
func TestClassifyMySQLErrors(t *testing.T) {
	cases := []struct {
		num  uint16
		want *errs.Error
	}{
		{1062, errs.ErrUniqueViolation},
		{1213, errs.ErrDeadlock},
		{1205, errs.ErrDeadlock},
	}
	for _, tc := range cases {
		got := classifyErr(&mysqldriver.MySQLError{Number: tc.num, Message: "x"})
		if !errors.Is(got, tc.want) {
			t.Fatalf("code %d 应映射 %s: %v", tc.num, tc.want.Code, got)
		}
	}
	unknown := errors.New("other")
	if got := classifyErr(unknown); got != unknown {
		t.Fatalf("未知错误应原样返回: %v", got)
	}
}

// v1.7.5：连接池配置生效（不再硬编码 20）。
func TestMySQLPoolConfig(t *testing.T) {
	if DefaultConfig().MaxOpenConns != 25 || DefaultConfig().MaxIdleConns != 10 {
		t.Fatalf("默认池配置不符: %+v", DefaultConfig())
	}
	db, err := OpenWithConfig("risego:risego@tcp(127.0.0.1:1)/risego", Config{
		MaxOpenConns: 7, MaxIdleConns: 3, ConnMaxLifetime: time.Minute, ConnMaxIdleTime: 30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, max := db.PoolStats()
	if max != 7 {
		t.Fatalf("MaxOpenConns 配置未生效: max=%d", max)
	}
}

// v1.7.7 P1-04：MySQL 适配器支持 DB.Ping/Close 透传；底层连接池关闭后 Ping 失败。
func TestMySQLPingAfterClose(t *testing.T) {
	db, err := Open("risego:risego@tcp(127.0.0.1:1)/risego?timeout=1s")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	db.Close()
	if err := db.Ping(context.Background()); err == nil {
		t.Fatal("关闭后 Ping 应返回错误")
	}
}

// v1.7.9：DSN 参数归一化与配置默认/收敛边界（不建立真实连接）。
func TestEnsureDSNParams(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"u:p@tcp(host:3306)/db", "u:p@tcp(host:3306)/db?parseTime=true&loc=UTC"},
		{"u:p@tcp(host:3306)/db?timeout=1s", "u:p@tcp(host:3306)/db?timeout=1s&parseTime=true&loc=UTC"},
		{"u:p@tcp(host:3306)/db?parseTime=true&loc=Local", "u:p@tcp(host:3306)/db?parseTime=true&loc=Local"},
		{"u:p@tcp(host:3306)/db?parseTime=false", "u:p@tcp(host:3306)/db?parseTime=false"},
	}
	for _, tc := range cases {
		if got := ensureDSNParams(tc.in); got != tc.want {
			t.Fatalf("ensureDSNParams(%q)=%q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMySQLOpenValidationAndDefaults(t *testing.T) {
	if _, err := Open(""); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空 DSN 应 invalid_argument: %v", err)
	}
	db, err := OpenWithConfig("u:p@tcp(127.0.0.1:1)/db", Config{
		MaxOpenConns: 0, MaxIdleConns: 50, ConnMaxLifetime: -1, ConnMaxIdleTime: -1,
	})
	if err != nil {
		t.Fatalf("默认配置 OpenWithConfig: %v", err)
	}
	defer db.Close()
	if _, _, max := db.PoolStats(); max != 25 {
		t.Fatalf("默认 MaxOpenConns 应归一为 25，实际 %d", max)
	}
	db2, err := OpenWithConfig("u:p@tcp(127.0.0.1:1)/db", Config{MaxOpenConns: 3, MaxIdleConns: 10})
	if err != nil {
		t.Fatalf("收敛配置 OpenWithConfig: %v", err)
	}
	defer db2.Close()
	if _, _, max := db2.PoolStats(); max != 3 {
		t.Fatalf("显式 MaxOpenConns 应保留 3，实际 %d", max)
	}
}
