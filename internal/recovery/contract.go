// Package recovery learns a bounded change to a script's failure behavior.
// A policy is data, never shell source. Neither compiler nor evaluator runs
// commands from a trace.
package recovery

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
)

// Contract is generated only for literal workflows corroborated by multiple
// independent successful sessions. It describes call order, not remote state.
type Contract struct {
	Outputs   []string `json:"stable_stdout"`
	Project   string   `json:"project_digest"`
	Steps     []string `json:"command_digests"`
	FirstRead int      `json:"first_read"` // one-based start of the read-only suffix
	Sessions  int      `json:"sessions"`
	Script    string   `json:"script_digest"`
}

// Call contains only the input and a fingerprint of a short, complete
// stdout. Dynamic or unavailable outputs provide no output assertion.
type Call struct {
	Command string
	Output  string
}

func Signal(stdout string) string {
	if strings.TrimSpace(stdout) == "" || len(stdout) > 4096 {
		return ""
	}
	return Digest(strings.TrimSpace(stdout))
}

func Digest(value string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
}

// Recognize complete commands. Unknown flags (including --raw), arbitrary
// paths, shell operators and writes are never eligible. This allowlist only
// constrains which actions may be learned; it grants no retry by itself.
var safeRead = regexp.MustCompile(`^(?:\./bin/)?(?:kubectl (?:rollout status deployment/[a-z0-9][a-z0-9.-]*|get (?:pods|deployments|services)(?: -o (?:wide|json))?)(?: -n [a-z0-9][a-z0-9-]*)?|gh run (?:list|view [1-9][0-9]* --log-failed))$`)
var simple = regexp.MustCompile(`^[a-zA-Z0-9._/:=-]+(?: [a-zA-Z0-9._/:=-]+)*$`)

// IsRead is the structural ceiling on learnable steps.
func IsRead(cmd string) bool { return safeRead.MatchString(cmd) }

// Infer derives a trace evaluator, independent of any particular fault.
// The template and successful observations must agree byte for byte.
func Infer(project string, commands []string, observations [][]Call) *Contract {
	if project == "" || len(commands) < 2 || len(observations) < 3 {
		return nil
	}
	for _, row := range observations {
		if len(row) != len(commands) {
			return nil
		}
	}
	c := &Contract{Project: Digest(project), Sessions: len(observations), FirstRead: 1}
	for i, command := range commands {
		output := observations[0][i].Output
		for _, row := range observations {
			if row[i].Command != command {
				return nil
			}
			if row[i].Output != output {
				output = ""
			}
		}
		if !simple.MatchString(command) || strings.Contains(strings.SplitN(command, " ", 2)[0], "=") {
			return nil
		}
		if !IsRead(command) {
			output = ""
			c.FirstRead = i + 2
		}
		c.Outputs = append(c.Outputs, output)
		c.Steps = append(c.Steps, Digest(command))
	}
	for _, output := range c.Outputs[c.FirstRead-1:] {
		if output != "" {
			return c
		}
	}
	return nil
}

// Require a stable signal for the read we might repeat. The remaining
// steps still have to execute in order even when their output varies.
func (c Contract) canRetry(step int) bool {
	return len(c.Outputs) == len(c.Steps) && c.Sessions >= 3 && step > 0 && step >= c.FirstRead &&
		step <= len(c.Steps) && c.Outputs[step-1] != ""
}

func (c Contract) eligible(step int, argv []string) bool {
	command := strings.Join(argv, " ")
	return c.canRetry(step) && IsRead(command) && c.Steps[step-1] == Digest(command)
}
