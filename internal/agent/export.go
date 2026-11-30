package agent

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

const snapshotName = ".claude-mem/claude-mem.db"

func (a *Agent) exportMemory(ctx context.Context) error {
	roots, err := filepath.Glob(filepath.Join(a.home, ".claude", "projects", "*", "memory"))
	if err != nil {
		return fmt.Errorf("finding memory dirs: %w", err)
	}

	tw := tar.NewWriter(a.stdout)

	for _, root := range roots {
		if err := a.addTree(tw, root); err != nil {
			return err
		}
	}

	if err := a.addDatabase(ctx, tw); err != nil {
		return err
	}

	if err := tw.Close(); err != nil {
		return fmt.Errorf("closing archive: %w", err)
	}

	return nil
}

func (a *Agent) addTree(tw *tar.Writer, root string) error {
	if !isRealDir(root) || !isRealDir(filepath.Dir(root)) {
		return nil
	}

	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walking %s: %w", path, err)
		}

		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}

		return a.addMember(tw, path, d)
	})
}

func (a *Agent) addDatabase(ctx context.Context, tw *tar.Writer) error {
	db := filepath.Join(a.home, filepath.FromSlash(snapshotName))

	info, err := os.Lstat(db)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("snapshotting claude-mem: %w", err)
	}

	if !info.Mode().IsRegular() {
		return nil
	}

	tmp, err := os.MkdirTemp(a.home, ".xena-export-")
	if err != nil {
		return fmt.Errorf("snapshotting claude-mem: %w", err)
	}
	defer os.RemoveAll(tmp)

	snapshot := filepath.Join(tmp, "claude-mem.db")

	// #nosec G204 -- a.sqlite is fixed in main and the arguments are the database and snapshot paths under home.
	cmd := exec.CommandContext(ctx, a.sqlite, "-readonly", db, ".backup "+snapshot)
	cmd.Dir = a.home
	cmd.Env = []string{"HOME=" + a.home, cleanPath}
	cmd.Stderr = a.stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("snapshotting claude-mem: %w", err)
	}

	info, err = os.Stat(snapshot)
	if err != nil {
		return fmt.Errorf("snapshotting claude-mem: %w", err)
	}

	h, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return fmt.Errorf("building header for %s: %w", snapshotName, err)
	}

	h.Name = snapshotName
	h.Uname, h.Gname = "", ""

	if err := tw.WriteHeader(h); err != nil {
		return fmt.Errorf("writing header for %s: %w", snapshotName, err)
	}

	return copyFile(tw, snapshot)
}

func (a *Agent) addMember(tw *tar.Writer, path string, d fs.DirEntry) error {
	info, err := d.Info()
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}

	rel, err := filepath.Rel(a.home, path)
	if err != nil {
		return fmt.Errorf("naming %s: %w", path, err)
	}

	h, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return fmt.Errorf("building header for %s: %w", rel, err)
	}

	h.Name = filepath.ToSlash(rel)
	h.Uname, h.Gname = "", ""

	if d.IsDir() {
		h.Name += "/"
	}

	if err := tw.WriteHeader(h); err != nil {
		return fmt.Errorf("writing header for %s: %w", rel, err)
	}

	if d.IsDir() {
		return nil
	}

	return copyFile(tw, path)
}

func copyFile(w io.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	defer f.Close()

	if _, err := io.Copy(w, f); err != nil {
		return fmt.Errorf("copying %s: %w", path, err)
	}

	return nil
}

func isRealDir(path string) bool {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) || err != nil {
		return false
	}

	return info.IsDir()
}
