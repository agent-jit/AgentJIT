package search

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// CopyTo checks the bytes given to a new generator, evaluator or exporter.
// The caller owns dst. Separate directories are not a process sandbox.
func (c Candidate) CopyTo(root, dst string) error {
	if err := os.CopyFS(dst, os.DirFS(c.Dir(root))); err != nil {
		return err
	}
	got, err := Digest(dst)
	if err != nil {
		return err
	}
	if got != c.Digest {
		return fmt.Errorf("candidate %d changed after generation", c.ID)
	}
	return nil
}

// Digest identifies the file tree, including empty directories and executable
// bits. Links and special files cannot form part of an exportable snapshot.
func Digest(root string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			_, _ = fmt.Fprintf(h, "dir %q\n", name)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported candidate file %q", name)
		}
		_, _ = fmt.Fprintf(h, "file %q %o %d\n", name, info.Mode()&0111, info.Size())
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(h, f)
		return err
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
