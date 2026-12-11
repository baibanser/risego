package database_test

import (
	"context"
)

// nilContext 返回可用于 panic 用例的 ctx（执行发生在 panic 前，安全）。
func nilContext() context.Context { return context.Background() }
