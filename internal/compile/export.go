package compile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/agent-jit/agentjit/internal/config"
	"github.com/agent-jit/agentjit/internal/search"
	"github.com/agent-jit/agentjit/internal/skills"
)

// Local destinations are derived from session directories, never from a path
// supplied by a generated skill. The model sees a staging path for each root.
func localOutputs(sessions []SessionSummary, dir string) map[string]string {
	outputs := make(map[string]string)
	for _, s := range sessions {
		project := s.WorkingDirectory
		if !filepath.IsAbs(project) || filepath.Clean(project) != project || outputs[project] != "" {
			continue
		}
		if info, err := os.Stat(project); err == nil && info.IsDir() {
			outputs[project] = filepath.Join(dir, "local", strconv.Itoa(len(outputs)))
		}
	}
	return outputs
}

func exportBatch(ctx context.Context, paths config.Paths, dir string, local map[string]string) (int, int, error) {
	var created, updated int
	export := func(from, to string, global bool) error {
		entries, err := os.ReadDir(from)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			draft, dst := filepath.Join(from, name), filepath.Join(to, name)
			prior, err := previousVersion(dst)
			if err != nil {
				return err
			}
			// Never merge unverified compiler output into a versioned bundle.
			if _, err := os.Lstat(filepath.Join(dst, programManifest)); err == nil {
				fmt.Printf("[AJ] Keeping installed program %s (use verified repair to update)\n", name)
				continue
			} else if !os.IsNotExist(err) {
				return err
			}
			// Keep any existing companion files the compiler did not regenerate.
			if prior != "" {
				if err := preserveFiles(dst, draft); err != nil {
					return err
				}
			}
			digest, err := search.Digest(draft)
			if err != nil {
				return err
			}
			if err := install(ctx, draft, dst, prior, digest); err != nil {
				return err
			}
			if prior == "" {
				created++
			} else {
				updated++
			}
			fmt.Printf("[AJ] Generated skill: %s\n", dst)
			// A custom AJ_HOME (notably aj bench) must not alter the user's global inventory.
			if global && os.Getenv("AJ_HOME") == "" {
				linkGlobal(paths, name)
			}
		}
		return nil
	}
	if err := export(filepath.Join(dir, "skills"), paths.Skills, true); err != nil {
		return created, updated, err
	}
	for project, from := range local {
		if _, err := os.Stat(from); os.IsNotExist(err) {
			continue
		}
		// Do not follow a project's links when routing a local draft.
		base := filepath.Join(project, ".claude")
		for _, component := range []string{project, base, filepath.Join(base, "skills")} {
			if info, err := os.Lstat(component); err == nil && !info.IsDir() {
				return created, updated, fmt.Errorf("refusing local skill destination %q", component)
			}
		}
		if err := export(from, filepath.Join(base, "skills"), false); err != nil {
			return created, updated, err
		}
	}
	return created, updated, nil
}

func linkGlobal(paths config.Paths, name string) {
	dest, err := config.ClaudeSkillsGlobal()
	if err == nil {
		// Never replace a link to a skill owned by another tool.
		if target, readErr := os.Readlink(filepath.Join(dest, name)); readErr == nil {
			if target != filepath.Join(paths.Skills, name) {
				log.Printf("[AJ] Keeping existing link for %s", name)
			}
			return
		}
		err = skills.LinkSkill(paths.Skills, dest, name)
	}
	if err != nil {
		log.Printf("[AJ] Cannot link skill %s: %v", name, err)
	}
}

func validName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\") && filepath.IsLocal(name)
}

func checkSkill(dir string) error {
	info, err := os.Stat(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("missing skill instructions in %q", dir)
	}
	data, err := os.ReadFile(filepath.Join(dir, "metadata.json"))
	if err != nil {
		return err
	}
	var meta struct {
		GeneratedBy string `json:"generated_by"`
	}
	if json.Unmarshal(data, &meta) != nil || (meta.GeneratedBy != "aj" && meta.GeneratedBy != "aj-deterministic" && meta.GeneratedBy != "aj-llm") {
		return fmt.Errorf("refusing unmanaged skill %q", dir)
	}
	return nil
}

func previousVersion(dst string) (string, error) {
	if _, err := os.Lstat(dst); os.IsNotExist(err) {
		return "", nil
	}
	digest, err := search.Digest(dst)
	if err != nil {
		return "", err
	}
	return digest, checkSkill(dst)
}

// preserveFiles runs only for unverified, incremental generation. The checked
// path must install exactly the file set presented to the evaluator.
func preserveFiles(old, draft string) error {
	return filepath.WalkDir(old, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(old, path)
		if err != nil {
			return err
		}
		target := filepath.Join(draft, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unsupported file %q", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

// install prepares a full sibling on the destination filesystem. If another
// compile changed the seed, or the swap fails, preserve the old version.
func install(ctx context.Context, draft, dst, prior, digest string) error {
	if !validName(filepath.Base(dst)) {
		return fmt.Errorf("invalid skill name %q", dst)
	}
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(parent), ".aj-install-")
	if err != nil {
		return err
	}
	defer func() {
		if tmp != "" {
			_ = os.RemoveAll(tmp)
		}
	}()
	next := filepath.Join(tmp, "new")
	if err := os.CopyFS(next, os.DirFS(draft)); err != nil {
		return err
	}
	got, err := search.Digest(next)
	if err != nil {
		return err
	}
	if got != digest {
		return fmt.Errorf("candidate changed before install")
	}
	if err := checkSkill(next); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if prior == "" {
		if _, err := os.Lstat(dst); !os.IsNotExist(err) {
			return fmt.Errorf("skill already exists: %s", dst)
		}
		return os.Rename(next, dst)
	}
	old := filepath.Join(tmp, "old")
	if err := os.Rename(dst, old); err != nil {
		return err
	}
	rollback := func(cause error) error {
		if err := os.Rename(old, dst); err != nil {
			tmp = "" // Never remove a backup if rollback failed.
			return errors.Join(cause, fmt.Errorf("restore previous skill from %s: %w", old, err))
		}
		return cause
	}
	before, err := search.Digest(old)
	if err != nil {
		return rollback(err)
	}
	if before != prior {
		return rollback(fmt.Errorf("skill changed during compilation: %s", dst))
	}
	if err := ctx.Err(); err != nil {
		return rollback(err)
	}
	if err := os.Rename(next, dst); err != nil {
		return rollback(err)
	}
	return nil
}
