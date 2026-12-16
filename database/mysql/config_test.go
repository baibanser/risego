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
