//go:build integration

package risego_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/baibanser/risego/v2/internal/testpg"
)

// F-01: generated tp51 BelongsTo project must pass real PostgreSQL integration tests.
func TestGeneratedTP51BelongsToIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode skips PostgreSQL integration")
	}
	bin := buildRise(t)
	repo := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "tp51app")
	runCmd(t, work, bin, "new", project, "--module", "example.com/tp51app")
	runCmd(t, project, "go", "mod", "edit",
		"-replace", "github.com/baibanser/risego/v2="+repo)
	runCmd(t, project, bin, "make:resource", "User", "--dir", "billing", "--auth=none",
		"--timestamps=tp51", "--field", "name:string:64")
	runCmd(t, project, bin, "make:resource", "Order", "--dir", "billing", "--auth=none",
		"--timestamps=tp51", "--field", "title:string:64,user_id:bigint:ref=user.id:belongs=User")
	runCmd(t, project, "go", "mod", "tidy")

	dsn := testpg.DSN(t)
	env := append(os.Environ(), "GOFLAGS=-mod=readonly", "GOPROXY=off",
		"RISEGO_TEST_PG_DSN="+dsn)
	cmd := exec.Command("go", "test", "-tags", "integration", "./app/billing/service", "-count=1")
	cmd.Dir = project
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated tp51 BelongsTo integration failed: %v\n%s", err, out)
	}
}
