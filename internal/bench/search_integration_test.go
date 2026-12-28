package bench

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent-jit/agentjit/internal/search"
)

// A small multi-file migration tool exercises the engine without a skill,
// Claude Code or a trace. Both revisions build. Only one preserves function
// values in the input. These are fixed proposals for this synthetic fixture.
func TestSearchMigrationProgram(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("fixture requires sh")
	}
	generate := func(_ context.Context, dir string, step search.Step, previous search.Verdict) error {
		if step.Parent == 0 {
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/migrate-tool\n\ngo 1.22\n"), 0600); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(`package main
import "os"
func main(){
 for _,name:=range os.Args[1:]{
  b,err:=os.ReadFile(name)
  if err!=nil{panic(err)}
  if err:=os.WriteFile(name,[]byte(rewrite(string(b))),0600);err!=nil{panic(err)}
 }
}`), 0600); err != nil {
				return err
			}
		}
		from, to := "OldName", "NewName"
		if previous.Feedback == "preserve function values" {
			from, to = "OldName(", "NewName("
		}
		source := fmt.Sprintf(`package main
import "strings"
func rewrite(input string)string{return strings.ReplaceAll(input,%q,%q)}`, from, to)
		return os.WriteFile(filepath.Join(dir, "rewrite.go"), []byte(source), 0600)
	}
	evaluate := func(ctx context.Context, dir string, phase search.Phase) (search.Verdict, error) {
		tool := filepath.Join(dir, "tool")
		build := exec.CommandContext(ctx, "go", "build", "-o", tool, ".")
		build.Dir = dir
		if out, err := build.CombinedOutput(); err != nil {
			return search.Verdict{}, fmt.Errorf("build: %w: %s", err, out)
		}
		n := 2
		if phase == search.Holdout {
			n = 5
		}
		task, err := (MigrateFixture{}).Generate(t.TempDir(), n)
		if err != nil {
			return search.Verdict{}, err
		}
		files := make([]string, n)
		for i := range n {
			files[i] = filepath.Join(task.RepoDir, fmt.Sprintf("mod%d.go", i))
		}
		ref := "\nvar keep = OldName\n"
		input, err := os.ReadFile(files[n-1])
		if err != nil {
			return search.Verdict{}, err
		}
		if err := os.WriteFile(files[n-1], append(input, ref...), 0600); err != nil {
			return search.Verdict{}, err
		}
		if err := exec.CommandContext(ctx, tool, files...).Run(); err != nil {
			return search.Verdict{}, err
		}
		ok, err := (CommandVerifier{}).Verify(ctx, task)
		if err != nil || !ok {
			return search.Verdict{}, fmt.Errorf("fixture check: pass=%v err=%v", ok, err)
		}
		changed, err := os.ReadFile(files[n-1])
		if err != nil {
			return search.Verdict{}, err
		}
		if !strings.HasSuffix(string(changed), ref) {
			return search.Verdict{Feedback: "preserve function values"}, nil
		}
		return search.Verdict{Pass: true, Score: float64(n)}, nil
	}
	r, err := search.Run(t.Context(), t.TempDir(), search.Plan{Rounds: 1, Width: 1}, generate, evaluate)
	if err != nil || r.Selected != 2 || r.Holdout == nil || r.Holdout.Score != 5 {
		t.Fatalf("result %+v, error %v", r, err)
	}
}
