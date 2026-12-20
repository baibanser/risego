package queue_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/queue"
)

// v1.7.11 P2-06：Dispatch 对 nil backend/job 显式校验，不再运行期 panic。
func TestDispatchRejectsNil(t *testing.T) {
	ctx := context.Background()
	if err := queue.Dispatch(ctx, nil, noopJob{}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil backend 应 invalid_argument: %v", err)
	}
	if err := queue.Dispatch(ctx, &traceSpecCapture{}, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil job 应 invalid_argument: %v", err)
	}
}
