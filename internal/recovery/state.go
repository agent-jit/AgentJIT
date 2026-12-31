package recovery

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/stats"
)

const (
	pending   = "pending"
	enabled   = "retry-once"
	suspended = "suspended"
	lifetime  = 7 * 24 * time.Hour
)

type record struct {
	State    string    `json:"state"`
	At       time.Time `json:"at"`
	Ticket   string    `json:"ticket,omitempty"`
	Skill    string    `json:"skill"`
	Step     int       `json:"step"`
	Exit     int       `json:"exit"`
	Contract Contract  `json:"contract"`
}

var keyFormat = regexp.MustCompile(`^[0-9a-f]{64}$`)
var transient = regexp.MustCompile(`^(?:Error from server \((?:ServerTimeout|ServiceUnavailable|TooManyRequests)\): )?(?:HTTP (?:408|429|502|503|504)|context deadline exceeded|i/o timeout|temporarily unavailable)$`)

func statePath(paths config.Paths, key string) string {
	return filepath.Join(paths.Root, "recovery", key+".json")
}

func load(paths config.Paths, key string) (record, bool) {
	var r record
	if !keyFormat.MatchString(key) {
		return r, false
	}
	data, err := os.ReadFile(statePath(paths, key))
	if err != nil || json.Unmarshal(data, &r) != nil {
		return r, false
	}
	return r, true
}

func save(paths config.Paths, key string, r record) error {
	if !keyFormat.MatchString(key) {
		return fmt.Errorf("invalid recovery key")
	}
	path := statePath(paths, key)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".policy-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil {
		return err
	} else if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	switch r.State {
	case pending:
		stats.AppendRecovery(paths.Stats, stats.Receipt)
	case enabled:
		stats.AppendRecovery(paths.Stats, stats.Learned)
	case suspended:
		stats.AppendRecovery(paths.Stats, stats.Suspended)
	}
	return nil
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file")
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func active(paths config.Paths, script string) (string, *Contract) {
	path, err := filepath.EvalSymlinks(script)
	if err != nil {
		return "", nil
	}
	dir := filepath.Dir(filepath.Dir(path))
	name := filepath.Base(dir)
	skills, err := filepath.Abs(paths.Skills)
	if err != nil {
		return "", nil
	}
	root, err := filepath.EvalSymlinks(skills)
	if err != nil || filepath.Dir(dir) != root || path != filepath.Join(dir, "scripts", name+".sh") {
		return "", nil
	}
	var meta struct {
		GeneratedBy string    `json:"generated_by"`
		Recovery    *Contract `json:"recovery"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "metadata.json"))
	if err != nil || json.Unmarshal(data, &meta) != nil || meta.GeneratedBy != "aj-deterministic" || meta.Recovery == nil {
		return "", nil
	}
	d, err := fileDigest(path)
	if err != nil || d != meta.Recovery.Script {
		return "", nil
	}
	return name, meta.Recovery
}

// Decide is called only after a failed read. A cold miss creates a receipt
// which the original harness can corroborate via its normal completion hooks.
// Never persist raw argv, stderr or environment values in the policy store.
func Decide(paths config.Paths, script string, step, status int, argv []string, stderr io.Reader) string {
	if len(argv) == 0 || status < 1 || status >= 126 {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(stderr, 4097))
	if err != nil || len(raw) > 4096 || !transient.MatchString(strings.TrimSpace(string(raw))) {
		return ""
	}
	path, err := filepath.Abs(script)
	if err != nil {
		return ""
	}
	name, c := active(paths, path)
	cwd, err := os.Getwd()
	if err != nil || c == nil || c.Project != Digest(cwd) || !c.eligible(step, argv) {
		return ""
	}
	tool, err := exec.LookPath(argv[0])
	if err != nil {
		return ""
	}
	digest, err := fileDigest(tool)
	if err != nil {
		return ""
	}
	scope := []string{"read-v1", name, c.Project, c.Script, strings.Join(c.Outputs, ":"), c.Steps[step-1], fmt.Sprint(step), fmt.Sprint(status), string(raw), tool, digest,
		os.Getenv("KUBECONFIG"), os.Getenv("GH_HOST"), os.Getenv("HOME")}
	key := Digest(strings.Join(scope, "\x00"))
	if r, ok := load(paths, key); ok && time.Since(r.At) >= 0 && time.Since(r.At) < lifetime {
		switch r.State {
		case enabled:
			return "retry:" + key
		case suspended:
			return ""
		}
	}
	r := record{State: pending, At: time.Now().UTC(), Ticket: rand.Text(), Skill: name, Step: step, Exit: status, Contract: *c}
	if err := save(paths, key, r); err != nil {
		return ""
	}
	return "observe:" + key + ":" + r.Ticket
}

// Verify each successful read from the retry through the end of the script.
// An output mismatch at any of these steps must return control to the caller.
func Verify(paths config.Paths, key string, step int, stdout io.Reader) error {
	r, ok := load(paths, key)
	if !ok || r.State != enabled || r.Step < 1 || step < r.Step || step > len(r.Contract.Outputs) || time.Since(r.At) >= lifetime {
		return fmt.Errorf("no active recovery")
	}
	if want := r.Contract.Outputs[step-1]; want != "" {
		raw, err := io.ReadAll(io.LimitReader(stdout, 4097))
		if err != nil || Signal(string(raw)) != want {
			return fmt.Errorf("output mismatch")
		}
	}
	if step == len(r.Contract.Outputs) {
		stats.AppendRecovery(paths.Stats, stats.Matched)
	}
	return nil
}

// Suspend a learned policy if the extra attempt itself failed.
func Suspend(paths config.Paths, key string) error {
	r, ok := load(paths, key)
	if !ok || r.State != enabled {
		return nil
	}
	r.State = suspended
	r.At = time.Now().UTC()
	return save(paths, key, r)
}
