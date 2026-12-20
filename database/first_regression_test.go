package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// 回归：First/Value 的单行查询不得残留默认 LIMIT 0
// （曾生成 "LIMIT 0 LIMIT 1" 语法错误 / 被吞掉导致恒空集，见 v1.0.1 后修复）。
func TestFirstAndValueSingleLimit(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("user").Where("id", 1)
	b.SetQuerierForTest(fq)

	if _, err := b.First(context.Background()); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("空集 First 应 ErrNotFound: %v", err)
	}
	sql := fq.querySQL[0]
	if !strings.HasSuffix(sql, `LIMIT 1`) || strings.Contains(sql, `LIMIT 0`) {
		t.Fatalf("First SQL 应恰好一个 LIMIT 1（无 LIMIT 0 残留）: %s", sql)
	}

	if _, err := b.Value(context.Background(), "username"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("空集 Value 应 ErrNotFound: %v", err)
	}
	if !strings.HasSuffix(fq.querySQL[1], `LIMIT 1`) || strings.Contains(fq.querySQL[1], `LIMIT 0`) {
		t.Fatalf("Value SQL 应恰好一个 LIMIT 1: %s", fq.querySQL[1])
	}
}
