// Package evaluator compares shadow checks without deciding whether to install
// a program. Only the caller's trusted adapter may run generated source.
package evaluator

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const maxArtifact = 8 << 20

var errUnreadable = errors.New("unreadable or unsupported artifact")

type Rules struct {
	Output string            `json:"output"`
	Format string            `json:"format"`
	Keys   map[string]string `json:"keys,omitempty"`
	Header []string          `json:"header,omitempty"`
}

// Read only named, bounded local artifacts. A symlink must not allow a
// recorded output path to read outside the supplied example.
func readFile(dir, name string, limit int64) ([]byte, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name || name == "." {
		return nil, errors.New("expected a relative artifact path")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errUnreadable
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errUnreadable
	}
	return data, nil
}

func observe(dir, name string) (Rules, error) {
	data, err := readFile(dir, name, maxArtifact)
	if err != nil {
		return Rules{}, err
	}
	if len(data) == 0 {
		return Rules{}, errors.New("empty output")
	}
	r := Rules{Output: name, Format: "file"}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json":
		var value any
		if err := json.Unmarshal(data, &value); err != nil {
			return Rules{}, err
		}
		r.Format = fmt.Sprintf("json:%T", value)
		if object, ok := value.(map[string]any); ok {
			r.Keys = map[string]string{}
			for key, v := range object {
				r.Keys[key] = fmt.Sprintf("%T", v)
			}
		}
	case ".csv":
		reader := csv.NewReader(bytes.NewReader(data))
		r.Format = "csv"
		if r.Header, err = reader.Read(); err != nil {
			return Rules{}, err
		}
		if _, err = reader.Read(); err != nil {
			return Rules{}, errors.New("expected CSV data")
		}
		reader.ReuseRecord = true
		for {
			_, err = reader.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return Rules{}, err
			}
		}
	case ".docx":
		r.Format = "docx"
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return Rules{}, err
		}
		for _, name := range []string{"[Content_Types].xml", "word/document.xml"} {
			if !slices.ContainsFunc(z.File, func(f *zip.File) bool { return f.Name == name }) {
				return Rules{}, errors.New("DOCX part missing")
			}
		}
	}
	return r, nil
}

// Infer only constraints shared by all examples. A key with different types
// remains required but its type is unconstrained.
func infer(examples []string, name string) (Rules, error) {
	if len(examples) < 3 || len(examples) > 32 {
		return Rules{}, errors.New("provide 3–32 distinct successful example directories")
	}
	var rules Rules
	seen := map[string]bool{}
	for i, dir := range examples {
		path, err := filepath.Abs(dir)
		if err != nil {
			return Rules{}, err
		}
		canonical, err := filepath.EvalSymlinks(path)
		if err != nil {
			return Rules{}, err
		}
		if seen[canonical] {
			return Rules{}, errors.New("duplicate example directory")
		}
		seen[canonical] = true
		current, err := observe(dir, name)
		if err != nil {
			return Rules{}, fmt.Errorf("example %d: %w", i+1, err)
		}
		if i == 0 {
			rules = current
			continue
		}
		if current.Format != rules.Format || !slices.Equal(current.Header, rules.Header) {
			return Rules{}, errors.New("inconsistent example formats")
		}
		for key, kind := range rules.Keys {
			if next, ok := current.Keys[key]; !ok {
				delete(rules.Keys, key)
			} else if kind != next {
				rules.Keys[key] = "*"
			}
		}
	}
	return rules, nil
}

func (r Rules) check(dir string) Verdict {
	current, err := observe(dir, r.Output)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Verdict{Fail, "missing output"}
		}
		if errors.Is(err, os.ErrPermission) || errors.Is(err, errUnreadable) {
			return Verdict{Unknown, "unreadable output"}
		}
		return Verdict{Fail, "invalid output"}
	}
	if r.Format != current.Format || !slices.Equal(r.Header, current.Header) {
		return Verdict{Fail, "format changed"}
	}
	for key, kind := range r.Keys {
		if actual, ok := current.Keys[key]; !ok || kind != "*" && kind != actual {
			return Verdict{Fail, "missing or mistyped field"}
		}
	}
	return Verdict{Pass, "structure matched"}
}
