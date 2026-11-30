package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	keepDaily       = 30
	keepMonths      = 2
	fileMode        = 0o600
	dirMode         = 0o700
	mountPointField = 4

	archivePrefix = "xena-"
	archiveSuffix = ".tar.age"
	monthLayout   = "2006-01"
	backupDir     = "xena-backups"
	manifestName  = "MANIFEST.sha256"
)

var (
	ErrNotMounted = errors.New("backup drive not mounted")

	mountUnescaper = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
)

type Source struct {
	Name string
	Dir  string
}

type Backup struct {
	Age            string
	RecipientsFile string
	Sources        []Source
	Mount          string
	MountInfo      string
	Now            func() time.Time
	Logger         *slog.Logger
}

func (b Backup) Run(ctx context.Context) (string, error) {
	mounted, err := IsMountPoint(b.MountInfo, b.Mount)
	if err != nil {
		return "", err
	}

	if !mounted {
		return "", fmt.Errorf("refusing backup: %s is not a mount point: %w", b.Mount, ErrNotMounted)
	}

	dir := filepath.Join(b.Mount, backupDir)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}

	archive := filepath.Join(dir, archiveName(b.Now()))
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(archive)+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("creating %s: %w", archive, err)
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	if err := b.writeTemp(ctx, tmp); err != nil {
		_ = tmp.Close()
		return "", err
	}

	if err := os.Rename(tmp.Name(), archive); err != nil {
		return "", fmt.Errorf("renaming %s: %w", archive, err)
	}

	return archive, nil
}

func IsMountPoint(mountinfo, path string) (bool, error) {
	data, err := os.ReadFile(mountinfo)
	if err != nil {
		return false, fmt.Errorf("reading mountinfo: %w", err)
	}

	want := filepath.Clean(path)
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) <= mountPointField {
			continue
		}

		if filepath.Clean(mountUnescaper.Replace(fields[mountPointField])) == want {
			return true, nil
		}
	}

	return false, nil
}

func Prune(dir string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, archivePrefix+"*"+archiveSuffix))
	if err != nil {
		return nil, fmt.Errorf("pruning backups: %w", err)
	}

	days := make([]time.Time, 0, len(paths))
	for _, path := range paths {
		day, ok := archiveDay(filepath.Base(path))
		if ok {
			days = append(days, day)
		}
	}

	slices.SortFunc(days, func(a, b time.Time) int { return b.Compare(a) })

	var deleted []string
	months := map[string]bool{}
	for i, day := range days {
		month := day.Format(monthLayout)
		if i < keepDaily {
			continue
		}

		if !months[month] && len(months) < keepMonths {
			months[month] = true
			continue
		}

		name := archiveName(day)
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return deleted, fmt.Errorf("pruning backups: %w", err)
		}

		deleted = append(deleted, name)
	}

	return deleted, nil
}

func (b Backup) writeTemp(ctx context.Context, tmp *os.File) error {
	if err := tmp.Chmod(fileMode); err != nil {
		return fmt.Errorf("encrypting backup: %w", err)
	}

	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := b.writeTar(pw)
		_ = pw.CloseWithError(err)
		done <- err
	}()

	// #nosec G204 -- b.Age is the age binary from the secrets store and the only argument is the recipients path.
	cmd := exec.CommandContext(ctx, b.Age, "-e", "-R", b.RecipientsFile)
	cmd.Stdin = pr
	cmd.Stdout = tmp
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()

	_ = pr.Close()
	writeErr := <-done

	if writeErr != nil && !errors.Is(writeErr, io.ErrClosedPipe) {
		return writeErr
	}

	if runErr != nil {
		return fmt.Errorf("encrypting backup: %w", runErr)
	}

	if writeErr != nil {
		return fmt.Errorf("encrypting backup: %w", writeErr)
	}

	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("encrypting backup: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("encrypting backup: %w", err)
	}

	return nil
}

func (b Backup) writeTar(w io.Writer) error {
	tw := tar.NewWriter(w)

	var manifest bytes.Buffer
	for _, src := range b.Sources {
		if err := b.addSource(tw, src, &manifest); err != nil {
			return err
		}
	}

	h := &tar.Header{
		Name:     manifestName,
		Typeflag: tar.TypeReg,
		Mode:     fileMode,
		Size:     int64(manifest.Len()),
		ModTime:  b.Now(),
	}
	if err := tw.WriteHeader(h); err != nil {
		return fmt.Errorf("writing header for %s: %w", manifestName, err)
	}

	if _, err := tw.Write(manifest.Bytes()); err != nil {
		return fmt.Errorf("writing %s: %w", manifestName, err)
	}

	if err := tw.Close(); err != nil {
		return fmt.Errorf("closing archive: %w", err)
	}

	return nil
}

func (b Backup) addSource(tw *tar.Writer, src Source, manifest io.Writer) error {
	if _, err := os.Lstat(src.Dir); errors.Is(err, fs.ErrNotExist) {
		b.Logger.Info("skipping missing backup source", "source", src.Name, "dir", src.Dir)
		return nil
	}

	return filepath.WalkDir(src.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("reading %s: %w", p, err)
		}

		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}

		return addEntry(tw, src, p, d, manifest)
	})
}

func addEntry(tw *tar.Writer, src Source, p string, d fs.DirEntry, manifest io.Writer) error {
	info, err := d.Info()
	if err != nil {
		return fmt.Errorf("reading %s: %w", p, err)
	}

	rel, err := filepath.Rel(src.Dir, p)
	if err != nil {
		return fmt.Errorf("naming %s: %w", p, err)
	}

	h, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return fmt.Errorf("building header for %s: %w", p, err)
	}

	h.Name = path.Join(src.Name, filepath.ToSlash(rel))
	h.Uname, h.Gname = "", ""

	if d.IsDir() {
		h.Name += "/"
		if err := tw.WriteHeader(h); err != nil {
			return fmt.Errorf("writing header for %s: %w", h.Name, err)
		}

		return nil
	}

	f, err := os.Open(p)
	if err != nil {
		return fmt.Errorf("reading %s: %w", p, err)
	}
	defer f.Close()

	if err := tw.WriteHeader(h); err != nil {
		return fmt.Errorf("writing header for %s: %w", h.Name, err)
	}

	hash := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(tw, hash), f, h.Size); err != nil {
		return fmt.Errorf("reading %s: %w", p, err)
	}

	_, err = fmt.Fprintf(manifest, "%x  %q\n", hash.Sum(nil), h.Name)
	return err
}

func archiveName(day time.Time) string {
	return archivePrefix + day.Format(time.DateOnly) + archiveSuffix
}

func archiveDay(name string) (time.Time, bool) {
	day, ok := strings.CutPrefix(name, archivePrefix)
	if !ok {
		return time.Time{}, false
	}

	day, ok = strings.CutSuffix(day, archiveSuffix)
	if !ok {
		return time.Time{}, false
	}

	parsed, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return time.Time{}, false
	}

	return parsed, true
}
