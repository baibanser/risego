package cli_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cli"
	"github.com/baibanser/risego/v2/schedule"
)

func TestScheduleRunOnceFlag(t *testing.T) {
	runner := schedule.New().WithTickInterval(5 * time.Millisecond)
	root := cli.NewRootCommand(cli.Options{App: testApp(), Scheduler: runner})
	root.SetArgs([]string{"schedule:run", "--once"})
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("schedule:run --once: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("schedule:run --once 未在一轮后退出")
	}
}
