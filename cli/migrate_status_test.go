package cli_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/cli"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/migrate"
	"github.com/baibanser/risego/schema"
)

type cliMig struct{}

func (cliMig) Name() string { return "0001_cli_test" }
func (cliMig) Up(b *schema.Builder) error {
	b.Create("cli_test_tbl", func(t *schema.Table) { t.BigIncrements("id") })
	return nil
}
func (cliMig) Down(b *schema.Builder) error {
	b.DropTable("cli_test_tbl")
	return nil
}

// v1.7.5：migrate:status 经 cmd.OutOrStdout 输出（可被 Cobra SetOut 捕获）。
func TestMigrateStatusUsesCmdOut(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/cli.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := cli.NewRootCommand(cli.Options{
		App:        testApp(),
		DB:         db,
		Migrations: []migrate.Migration{cliMig{}},
	})
	root.SetArgs([]string{"migrate:status"})
	var sb strings.Builder
	root.SetOut(&sb)
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("migrate:status: %v", err)
	}
	out := sb.String()
	if !strings.Contains(out, "0001_cli_test") || !strings.Contains(out, "pending") {
		t.Fatalf("migrate:status 输出应经 cmd.OutOrStdout 捕获: %q", out)
	}
}
