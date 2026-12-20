package cli_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cli"
	"github.com/baibanser/risego/v2/queue"
)

type queueCLIBackend struct {
	failed  []queue.FailedJob
	retried []string
}

func (b *queueCLIBackend) Ensure(context.Context) error                     { return nil }
func (b *queueCLIBackend) Enqueue(context.Context, queue.EnqueueSpec) error { return nil }
func (b *queueCLIBackend) Claim(context.Context, time.Duration) (*queue.Claimed, error) {
	return nil, nil
}
func (b *queueCLIBackend) Complete(context.Context, string) error { return nil }
func (b *queueCLIBackend) Fail(context.Context, queue.Claimed, int, time.Time, string) error {
	return nil
}
func (b *queueCLIBackend) RequeueExpired(context.Context) (int64, error) { return 0, nil }
func (b *queueCLIBackend) Failed(context.Context, int) ([]queue.FailedJob, error) {
	return b.failed, nil
}
func (b *queueCLIBackend) RetryFailed(_ context.Context, ids []string) (int64, error) {
	b.retried = append(b.retried, ids...)
	return int64(len(ids)), nil
}
func (b *queueCLIBackend) Lag(context.Context) (float64, error) { return 0, nil }

// v1.7.7 阶段2：queue:failed / queue:retry CLI 运维命令（输出经 cmd.OutOrStdout）。
func TestQueueFailedAndRetryCLI(t *testing.T) {
	backend := &queueCLIBackend{failed: []queue.FailedJob{{
		ID: "41", Name: "send_mail", Error: "smtp down", MaxAttempts: 5, Priority: 2, TraceID: "tr-1",
	}}}
	worker := queue.NewWorker(backend, queue.HandlerRegistry{})
	root := cli.NewRootCommand(cli.Options{App: testApp(), Worker: worker})

	var out strings.Builder
	root.SetOut(&out)
	root.SetArgs([]string{"queue:failed", "--limit", "5"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("queue:failed: %v", err)
	}
	text := out.String()
	for _, want := range []string{"41", "send_mail", "max_attempts=5", "priority=2", "trace=tr-1", "smtp down"} {
		if !strings.Contains(text, want) {
			t.Fatalf("queue:failed 输出缺少 %q: %s", want, text)
		}
	}

	out.Reset()
	root.SetArgs([]string{"queue:retry", "41", "42"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("queue:retry: %v", err)
	}
	if !strings.Contains(out.String(), "requeued 2") || len(backend.retried) != 2 {
		t.Fatalf("queue:retry 输出/调用不符: out=%q retried=%v", out.String(), backend.retried)
	}
}

func TestQueueCLIRequiresWorker(t *testing.T) {
	root := cli.NewRootCommand(cli.Options{App: testApp()})
	for _, args := range [][]string{{"queue:failed"}, {"queue:retry", "1"}} {
		root.SetArgs(args)
		if err := root.ExecuteContext(context.Background()); err == nil || !strings.Contains(err.Error(), "cli.Options.Worker") {
			t.Fatalf("%v 应提示需要 Worker: %v", args, err)
		}
	}
}

func TestQueueWorkOnceFlag(t *testing.T) {
	backend := &queueCLIBackend{}
	worker := queue.NewWorker(backend, queue.HandlerRegistry{})
	root := cli.NewRootCommand(cli.Options{App: testApp(), Worker: worker})
	root.SetArgs([]string{"queue:work", "--once"})
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("queue:work --once: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queue:work --once 未在一轮后退出")
	}
}
