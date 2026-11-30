package backup

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	ErrUnsafeEntry    = errors.New("refusing entry: not a regular file or directory inside the target")
	ErrTargetNotEmpty = errors.New("restore target not empty")
	ErrHashMismatch   = errors.New("hash mismatch")
	ErrMissingFile    = errors.New("missing")
	ErrUnlisted       = errors.New("not in manifest")
)

func Restore(ctx context.Context, age, identity, archive, dir string) error {
	if err := checkTarget(dir); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// #nosec G204 -- age is the age binary from the secrets store and every argument is a path, never secret data.
	cmd := exec.CommandContext(ctx, age, "-d", "-i", identity, archive)
	cmd.Stderr = os.Stderr

	out, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("restoring backup: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("restoring backup: %w", err)
	}

	extractErr := extract(out, dir)
	if extractErr != nil {
		cancel()
	}

	_, _ = io.Copy(io.Discard, out)
	waitErr := cmd.Wait()

	if extractErr != nil {
		return extractErr
	}

	if waitErr != nil {
		return fmt.Errorf("restoring backup: %w", waitErr)
	}

	return nil
}

func Verify(ctx context.Context, age, identity, archive string) error {
	dir, err := os.MkdirTemp("", "xena-verify-")
	if err != nil {
		return fmt.Errorf("creating verify dir: %w", err)
	}
	defer os.RemoveAll(dir)

	if err := Restore(ctx, age, identity, archive, dir); err != nil {
		return err
	}

	return checkManifest(dir)
}

func checkTarget(dir string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("checking target %s: %w", dir, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("checking target %s: %w", dir, err)
	}

	if len(entries) > 0 {
		return fmt.Errorf("checking target %s: %w", dir, ErrTargetNotEmpty)
	}

	return nil
}

func extract(r io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("opening %s: %w", dir, err)
	}
	defer root.Close()

	tr := tar.NewReader(r)

	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("restoring backup: %w", err)
		}

		if err := extractEntry(root, tr, h); err != nil {
			return err
		}
	}
}

func extractEntry(root *os.Root, r io.Reader, h *tar.Header) error {
	name := path.Clean(h.Name)
	if !filepath.IsLocal(name) {
		return fmt.Errorf("checking entry %q: %w", h.Name, ErrUnsafeEntry)
	}

	switch h.Typeflag {
	case tar.TypeDir:
		if err := root.MkdirAll(name, dirMode); err != nil {
			return fmt.Errorf("creating %q: %w", name, err)
		}

		return nil
	case tar.TypeReg:
		return writeEntry(root, r, name)
	default:
		return fmt.Errorf("checking entry %q: %w", h.Name, ErrUnsafeEntry)
	}
}

func writeEntry(root *os.Root, r io.Reader, name string) error {
	if err := root.MkdirAll(path.Dir(name), dirMode); err != nil {
		return fmt.Errorf("creating dir for %q: %w", name, err)
	}

	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return fmt.Errorf("creating %q: %w", name, err)
	}

	_, err = io.Copy(f, r)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return fmt.Errorf("writing %q: %w", name, err)
	}

	return nil
}

func checkManifest(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("checking manifest: %w", err)
	}
	defer root.Close()

	data, err := root.ReadFile(manifestName)
	if err != nil {
		return fmt.Errorf("checking manifest: %w", err)
	}

	listed := map[string]bool{}
	for line := range strings.Lines(string(data)) {
		want, quoted, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "  ")
		if !ok {
			continue
		}

		name, err := strconv.Unquote(quoted)
		if err != nil {
			return fmt.Errorf("checking manifest: %q: %w", quoted, err)
		}

		listed[name] = true
		if err := checkFile(root, name, want); err != nil {
			return err
		}
	}

	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("checking manifest: %w", err)
		}

		if d.IsDir() || name == manifestName || listed[name] {
			return nil
		}

		return fmt.Errorf("checking manifest: %q: %w", name, ErrUnlisted)
	})
}

func checkFile(root *os.Root, name, want string) error {
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking manifest: %q: %w", name, ErrMissingFile)
	}

	if err != nil {
		return fmt.Errorf("checking manifest: %q: %w", name, err)
	}
	defer f.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return fmt.Errorf("checking manifest: %q: %w", name, err)
	}

	if hex.EncodeToString(hash.Sum(nil)) != want {
		return fmt.Errorf("checking manifest: %q: %w", name, ErrHashMismatch)
	}

	return nil
}
