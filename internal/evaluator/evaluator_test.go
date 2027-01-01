package evaluator

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, dir, file, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func histories(t *testing.T) []string {
	t.Helper()
	dirs := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	for i, example := range []string{
		`{"n":1, "id":"a", "note":true}`, `{"n":2, "id":[2]}`, `{"n":3, "id":"c"}`,
	} {
		put(t, dirs[i], "out.json", example)
	}
	return dirs
}

func TestCommonRules(t *testing.T) {
	examples := histories(t)
	r, err := infer(examples, "out.json")
	if err != nil || len(r.Keys) != 2 || r.Keys["id"] != "*" {
		t.Fatalf("unexpected common rules %+v, %v", r, err)
	}
	dir := t.TempDir()
	if r.check(dir).Label != Fail {
		t.Fatal("missing artifact passed")
	}
	for body, want := range map[string]string{
		`{"n":4,"id":true}`: Pass, `{"n":0}`: Fail, `{"n":"3","id":"a"}`: Fail,
		`[]`: Fail, `{`: Fail, "": Fail, strings.Repeat("x", maxArtifact+1): Unknown,
	} {
		put(t, dir, "out.json", body)
		if got := r.check(dir).Label; got != want {
			t.Errorf("length %d: got %s want %s", len(body), got, want)
		}
	}
	for _, paths := range [][]string{examples[:2], {examples[0], examples[1], examples[0] + "//"}} {
		if _, err := infer(paths, "out.json"); err == nil {
			t.Error("accepted insufficient examples")
		}
	}
	for _, path := range []string{"../out.json", filepath.Join(examples[0], "out.json"), "x/../out.json"} {
		if _, err := infer(examples, path); err == nil {
			t.Error("accepted unsafe path", path)
		}
	}
	if err := os.Symlink(filepath.Join(examples[0], "out.json"), filepath.Join(dir, "link.json")); err == nil {
		if _, err := observe(dir, "link.json"); err == nil {
			t.Fatal("followed symlink")
		}
	}
}

func TestCSVAndDOCX(t *testing.T) {
	dirs := histories(t)
	for _, dir := range dirs {
		put(t, dir, "out.csv", "a,b\n1,2\n")
	}
	r, err := infer(dirs, "out.csv")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"b,a\n1,2\n", "a,b\n", "a,b\n1,2\n1\n"} {
		put(t, dirs[0], "out.csv", body)
		if r.check(dirs[0]).Label != Fail {
			t.Fatal("accepted CSV", body)
		}
	}
	if _, err := infer(dirs, "out.csv"); err == nil {
		t.Fatal("accepted invalid examples")
	}
	for _, complete := range []bool{false, true} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		if _, err := w.Create("[Content_Types].xml"); err != nil {
			t.Fatal(err)
		}
		if complete {
			if _, err := w.Create("word/document.xml"); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		put(t, dirs[1], "out.docx", buf.String())
		if _, err := observe(dirs[1], "out.docx"); (err == nil) != complete {
			t.Fatalf("complete=%v: %v", complete, err)
		}
	}
}

func TestAgentSourceAndRevision(t *testing.T) {
	root := t.TempDir()
	opt := Options{Examples: histories(t), Output: "out.json", PromptOnly: true}
	put(t, opt.Examples[0], "request.md", "check the balance")
	ctx := context.Background()
	prompt, err := Build(ctx, root, "v1", opt, nil)
	if err != nil || !bytes.Contains(prompt, []byte("check the balance")) {
		t.Fatalf("prompt: %v", err)
	}
	if _, err := Load(root, "v1"); !os.IsNotExist(err) {
		t.Fatal("prompt saved a profile")
	}
	opt.PromptOnly = false
	opt.Source = strings.NewReader("first")
	if _, err := Build(ctx, root, "v1", opt, nil); err != nil {
		t.Fatal(err)
	}
	put(t, root, "feedback", "missing value")
	opt.Feedback = filepath.Join(root, "feedback")
	opt.Source = strings.NewReader("second")
	if _, err := Build(ctx, root, "v1", opt, nil); err != nil {
		t.Fatal(err)
	}
	put(t, opt.Examples[0], "request.md", "different request")
	opt.Source = strings.NewReader("third")
	if _, err := Build(ctx, root, "v1", opt, nil); err == nil {
		t.Fatal("mismatched revision accepted")
	}
	opt.Feedback = ""
	for _, bad := range []string{"  ", "```python", strings.Repeat("x", 65537)} {
		opt.Source = strings.NewReader(bad)
		if _, err := Build(ctx, root, "v1", opt, nil); err == nil {
			t.Fatal("expected invalid source")
		}
	}
	p, err := Load(root, "v1")
	if err != nil || p.Initial != "first" || p.Revised != "second" || p.FeedbackDigest != digest([]byte("missing value")) {
		t.Fatalf("lost previous profile: %+v %v", p, err)
	}
}

func TestShadowVerdicts(t *testing.T) {
	dirs := histories(t)
	rules, err := infer(dirs, "out.json")
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{Rules: rules, Initial: "first", Revised: "second"}
	ctx := context.Background()
	runner := filepath.Join(t.TempDir(), "trusted")
	if got := p.Check(ctx, runner, dirs[0], 1, nil); got.D.Label != Fail || got.A.Label != Fail {
		t.Fatal(got)
	}
	if got := p.Check(ctx, "relative", dirs[0], 0, nil); got.D.Label != Unknown || got.C.Label != Unknown {
		t.Fatal(got)
	}
	for _, data := range []string{`{}`, `{"verdict":"yes"}`, `{"verdict":"pass","extra":0}`, `{"verdict":"pass"}{}`, "invalid", `20% complete {"verdict":"pass"}`} {
		run := func(_ context.Context, _ string, _ []byte) ([]byte, error) { return []byte(data), nil }
		if got := p.Check(ctx, runner, dirs[0], 0, run); got.D.Label != Unknown || got.C.Label != Unknown {
			t.Fatal(got)
		}
	}
	run := func(_ context.Context, exe string, data []byte) ([]byte, error) {
		var req request
		if err := json.Unmarshal(data, &req); err != nil || exe != runner || req.Directory != dirs[0] || req.Digest != digest([]byte(req.Source)) {
			t.Fatal("invalid runner input", err)
		}
		if req.Source == "first" {
			return []byte(`{"verdict":"pass"}`), nil
		}
		return []byte(`{"verdict":"fail","reason":"private"}`), nil
	}
	got := p.Check(ctx, runner, dirs[0], 0, run)
	if got.B.Label != Pass || got.C.Label != Pass || got.D.Label != Fail {
		t.Fatal(got)
	}
	put(t, dirs[0], "out.json", "{}")
	if got := p.Check(ctx, runner, dirs[0], 0, nil); got.A.Label != Pass || got.B.Label != Fail || got.D.Label != Fail {
		t.Fatal(got)
	}
}
