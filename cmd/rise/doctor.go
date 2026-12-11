package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/database"
	goredis "github.com/redis/go-redis/v9"
)

// versionAtLeast 比较 go 版本（如 "1.24.3" ≥ "1.24"）。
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

// pingDB 数据库连通性（doctor）。
func pingDB(dsn string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		return err
	}
	pool.Close()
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
