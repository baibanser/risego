// Command pgcheck 检查 RISEGO_TEST_PG_DSN 是否可连接（AI 任务验收前置探测）。
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/baibanser/risego/v2/database"
)

func main() {
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "RISEGO_TEST_PG_DSN 未设置")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
