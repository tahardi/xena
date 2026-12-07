package memory

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/vmexec"
)

const (
	dumpTailBytes  = 64
	dumpHeadBytes  = 4096
	dumpSchemaMark = "CREATE "
	dumpEndMark    = "COMMIT;"
	reviewHint     = "run xena memory diff and xena memory reviewed DIGEST, or xena memory restore --latest"
)

var (
	ErrEmptyExport   = errors.New("empty memory export")
	ErrNoMemoryCopy  = errors.New("no memory copy to restore")
	ErrSecretsRemain = errors.New("secrets remain after redaction")
	ErrTornDatabase  = errors.New("incomplete claude-mem dump")
	ErrMissingDump   = errors.New("missing claude-mem dump")
)

type Result struct {
	Time       time.Time `json:"time"`
	Files      int       `json:"files"`
	Redactions int       `json:"redactions"`
}

type Sync struct {
	runner   vmexec.Runner
	dir      string
	gitleaks string
	now      func() time.Time
	logger   *slog.Logger
}

func NewSync(
	runner vmexec.Runner,
	dir string,
	gitleaks string,
	now func() time.Time,
	logger *slog.Logger,
) *Sync {
	return &Sync{runner: runner, dir: dir, gitleaks: gitleaks, now: now, logger: logger}
}

func (s *Sync) Pull(ctx context.Context, force bool) (Result, error) {
	unlock, err := Lock(ctx, s.dir)
	if err != nil {
		return Result{}, err
	}
	defer unlock()

	export, err := s.runner.Run(ctx, "memory-export", nil, nil)
	if err != nil {
		return Result{}, fmt.Errorf("exporting memory: %w", err)
	}

	staging, err := os.MkdirTemp(s.dir, ".staging-")
	if err != nil {
		return Result{}, fmt.Errorf("extracting memory: %w", err)
	}
	defer os.RemoveAll(staging)

	if _, err := Extract(bytes.NewReader(export), staging, DefaultLimits); err != nil {
		return Result{}, fmt.Errorf("extracting memory: %w", err)
	}

	if err := s.checkDump(staging, force); err != nil {
		return Result{}, fmt.Errorf("checking claude-mem dump: %w", err)
	}

	files, err := listFiles(staging)
	if err != nil {
		return Result{}, fmt.Errorf("extracting memory: %w", err)
	}

	if err := s.checkNotEmpty(len(files), force); err != nil {
		return Result{}, err
	}

	redactions, err := s.redact(ctx, staging)
	if err != nil {
		return Result{}, err
	}

	result := Result{Time: s.now(), Files: len(files), Redactions: redactions}
	if err := swapIn(s.dir, "current", staging, result.Time); err != nil {
		return Result{}, fmt.Errorf("swapping memory copy: %w", err)
	}

	data, err := json.Marshal(result)
	if err != nil {
		return Result{}, fmt.Errorf("writing last sync: %w", err)
	}

	if err := writeAtomic(filepath.Join(s.dir, "last-sync.json"), data); err != nil {
		return Result{}, fmt.Errorf("writing last sync: %w", err)
	}

	s.logger.Info("pulled memory", "files", result.Files, "redactions", result.Redactions)

	return result, nil
}

func (s *Sync) Restore(ctx context.Context, reviewed bool) error {
	unlock, err := Lock(ctx, s.dir)
	if err != nil {
		return err
	}
	defer unlock()

	tree := "current"
	if reviewed {
		tree = "reviewed"
	}

	src := filepath.Join(s.dir, tree)

	files, err := listFiles(src)
	if err != nil {
		return fmt.Errorf("importing memory: %w", err)
	}

	if len(files) == 0 {
		return noCopyError(reviewed)
	}

	archive, err := tarTree(src, files)
	if err != nil {
		return fmt.Errorf("importing memory: %w", err)
	}

	if _, err := s.runner.Run(ctx, "memory-import", nil, archive); err != nil {
		return fmt.Errorf("importing memory: %w", err)
	}

	return nil
}

func (s *Sync) checkDump(staging string, force bool) error {
	rel := filepath.Join("claude-mem", dumpMember)

	dump := filepath.Join(staging, rel)
	if _, err := os.Lstat(dump); errors.Is(err, fs.ErrNotExist) {
		return s.checkMissingDump(rel, force)
	}

	f, err := os.Open(dump)
	if err != nil {
		return err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}

	if err := checkDumpHead(f, info.Size()); err != nil {
		return err
	}

	return checkDumpTail(f, info.Size())
}

func (s *Sync) checkMissingDump(rel string, force bool) error {
	if force {
		return nil
	}

	_, err := os.Lstat(filepath.Join(s.dir, "current", rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	return fmt.Errorf(
		"%w; if the vm agent is older than this build run xena vm build, or xena memory sync --force to accept it",
		ErrMissingDump,
	)
}

func (s *Sync) checkNotEmpty(files int, force bool) error {
	if files > 0 || force {
		return nil
	}

	existing, err := listFiles(filepath.Join(s.dir, "current"))
	if err != nil {
		return fmt.Errorf("checking memory copy: %w", err)
	}

	if len(existing) > 0 {
		return fmt.Errorf(
			"checking memory export: %w; run xena memory restore, or xena memory sync --force to accept it",
			ErrEmptyExport,
		)
	}

	return nil
}

func (s *Sync) redact(ctx context.Context, staging string) (int, error) {
	findings, err := Scan(ctx, s.gitleaks, staging)
	if err != nil {
		return 0, err
	}

	redactions, err := Redact(staging, findings)
	if err != nil {
		return 0, fmt.Errorf("redacting memory: %w", err)
	}

	remaining, err := Scan(ctx, s.gitleaks, staging)
	if err != nil {
		return 0, err
	}

	if len(remaining) > 0 {
		return 0, fmt.Errorf("redacting memory: %w", ErrSecretsRemain)
	}

	return redactions, nil
}

func tarTree(dir string, files []string) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			return nil, err
		}

		hdr := &tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: fileMode, Size: int64(len(data))}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}

		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}

	if err := tw.Close(); err != nil {
		return nil, err
	}

	return &buf, nil
}

func noCopyError(reviewed bool) error {
	if reviewed {
		return fmt.Errorf("restoring memory: %w; %s", ErrNoMemoryCopy, reviewHint)
	}

	return fmt.Errorf("restoring memory: %w; run xena memory sync first", ErrNoMemoryCopy)
}

func checkDumpHead(f *os.File, size int64) error {
	head := make([]byte, min(size, dumpHeadBytes))
	if _, err := f.ReadAt(head, 0); err != nil {
		return err
	}

	if !strings.Contains(string(head), dumpSchemaMark) {
		return ErrTornDatabase
	}

	return nil
}

func checkDumpTail(f *os.File, size int64) error {
	tail := make([]byte, min(size, dumpTailBytes))
	if _, err := f.ReadAt(tail, size-int64(len(tail))); err != nil {
		return err
	}

	if !strings.HasSuffix(strings.TrimSpace(string(tail)), dumpEndMark) {
		return ErrTornDatabase
	}

	return nil
}
