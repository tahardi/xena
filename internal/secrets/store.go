package secrets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/tahardi/xena/internal/config"
)

const (
	suffix     = ".age"
	bundleFile = "secrets" + suffix
	dirMode    = 0o700
	fileMode   = 0o600

	waitDelay = time.Second
)

var (
	ErrNotFound    = errors.New("secret not found")
	ErrInvalidName = errors.New("invalid secret name")

	errBundleParse = errors.New("parsing secrets bundle: not a JSON object of names to values")

	ownFile = []string{"touch-check"}

	validName = regexp.MustCompile(`^[a-z0-9-]+$`)
)

type Store struct {
	Dir            string
	RecipientsFile string
	IdentityFile   string
	Age            string
	KillGroup      bool
	Prompt         io.Writer
}

func NewDefaultStore() (Store, error) {
	age, err := exec.LookPath("age")
	if err != nil {
		return Store{}, fmt.Errorf("finding age: %w", err)
	}

	return Store{
		Dir:            config.SecretsDir(),
		RecipientsFile: filepath.Join(config.ConfigDir(), "age-recipients.txt"),
		IdentityFile:   filepath.Join(config.ConfigDir(), "age-identities.txt"),
		Age:            age,
		Prompt:         os.Stdout,
	}, nil
}

func (s Store) Put(name string, value io.Reader) error {
	if err := checkName(name); err != nil {
		return err
	}

	ctx := context.Background()

	if slices.Contains(ownFile, name) {
		if err := s.encrypt(ctx, s.path(name), value); err != nil {
			return fmt.Errorf("encrypting secret %s: %w", name, err)
		}

		return nil
	}

	data, err := io.ReadAll(value)
	if err != nil {
		clear(data)
		return fmt.Errorf("reading secret %s: %w", name, err)
	}

	bundle, err := s.readBundle(ctx, "update secret "+name)
	if errors.Is(err, ErrNotFound) {
		bundle, err = map[string][]byte{}, nil
	}
	if err != nil {
		clear(data)
		return fmt.Errorf("reading secrets for %s: %w", name, err)
	}

	defer clearBundle(bundle)

	bundle[name] = data
	if err := s.WriteAll(ctx, bundle); err != nil {
		return fmt.Errorf("encrypting secret %s: %w", name, err)
	}

	return nil
}

func (s Store) Get(ctx context.Context, name string) ([]byte, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}

	if slices.Contains(ownFile, name) {
		return s.getOwnFile(ctx, name)
	}

	bundle, err := s.readBundle(ctx, "read secret "+name)
	if err != nil {
		return nil, fmt.Errorf("reading secret %s: %w", name, err)
	}

	value, ok := bundle[name]
	delete(bundle, name)
	clearBundle(bundle)

	if !ok {
		return nil, fmt.Errorf("reading secret %s: %w", name, ErrNotFound)
	}

	return value, nil
}

func (s Store) All(ctx context.Context) (map[string][]byte, error) {
	bundle, err := s.readBundle(ctx, "read your secrets")
	if err != nil {
		return nil, fmt.Errorf("reading secrets: %w", err)
	}

	return bundle, nil
}

func (s Store) Version(name string) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}

	path := s.bundlePath()
	if slices.Contains(ownFile, name) {
		path = s.path(name)
	}

	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("checking secret %s: %w", name, ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("checking secret %s: %w", name, err)
	}

	var inode uint64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		inode = st.Ino
	}

	return fmt.Sprintf("%d-%d-%d", inode, info.Size(), info.ModTime().UnixNano()), nil
}

func (s Store) List(ctx context.Context) ([]string, error) {
	bundle, err := s.readBundle(ctx, "list your secrets")
	if errors.Is(err, ErrNotFound) {
		bundle, err = map[string][]byte{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing secrets: %w", err)
	}

	names := slices.AppendSeq(make([]string, 0, len(bundle)+len(ownFile)), maps.Keys(bundle))
	clearBundle(bundle)

	for _, name := range ownFile {
		if _, err := os.Stat(s.path(name)); err == nil {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	return names, nil
}

func (s Store) Delete(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}

	if slices.Contains(ownFile, name) {
		return s.deleteOwnFile(name)
	}

	bundle, err := s.readBundle(ctx, "delete secret "+name)
	if err != nil {
		return fmt.Errorf("deleting secret %s: %w", name, err)
	}

	defer clearBundle(bundle)

	if _, ok := bundle[name]; !ok {
		return fmt.Errorf("deleting secret %s: %w", name, ErrNotFound)
	}

	clear(bundle[name])
	delete(bundle, name)

	if err := s.WriteAll(ctx, bundle); err != nil {
		return fmt.Errorf("deleting secret %s: %w", name, err)
	}

	return nil
}

func (s Store) Migrate(ctx context.Context) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(s.Dir, "*"+suffix))
	if err != nil {
		return nil, fmt.Errorf("listing old secret files: %w", err)
	}

	var old []string
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), suffix)
		if p != s.bundlePath() && validName.MatchString(name) && !slices.Contains(ownFile, name) {
			old = append(old, name)
		}
	}

	if len(old) == 0 {
		return nil, nil
	}

	bundle, err := s.readBundle(ctx, "read your secrets")
	if errors.Is(err, ErrNotFound) {
		bundle, err = map[string][]byte{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading secrets: %w", err)
	}

	defer clearBundle(bundle)

	var moved []string
	for _, name := range old {
		if _, ok := bundle[name]; ok {
			continue
		}

		value, err := s.decrypt(ctx, s.path(name), "read secret "+name)
		if err != nil {
			return nil, fmt.Errorf("decrypting old secret file %s%s: %w", name, suffix, err)
		}

		bundle[name] = value
		moved = append(moved, name)
	}

	if len(moved) == 0 {
		return nil, nil
	}

	if err := s.WriteAll(ctx, bundle); err != nil {
		return nil, fmt.Errorf("writing secrets: %w", err)
	}

	return moved, nil
}

func (s Store) WriteAll(ctx context.Context, bundle map[string][]byte) error {
	data, err := json.Marshal(bundle)
	if err != nil {
		return err
	}

	defer clear(data)

	return s.encrypt(ctx, s.bundlePath(), bytes.NewReader(data))
}

func (s Store) getOwnFile(ctx context.Context, name string) ([]byte, error) {
	path := s.path(name)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("reading secret %s: %w", name, ErrNotFound)
	}

	value, err := s.decrypt(ctx, path, "read secret "+name)
	if err != nil {
		return nil, fmt.Errorf("decrypting secret %s: %w", name, err)
	}

	return value, nil
}

func (s Store) deleteOwnFile(name string) error {
	err := os.Remove(s.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("deleting secret %s: %w", name, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("deleting secret %s: %w", name, err)
	}

	return nil
}

func (s Store) readBundle(ctx context.Context, reason string) (map[string][]byte, error) {
	path := s.bundlePath()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}

	data, err := s.decrypt(ctx, path, reason)
	if err != nil {
		return nil, fmt.Errorf("decrypting secrets bundle: %w", err)
	}

	defer clear(data)

	bundle := map[string][]byte{}
	if err := json.Unmarshal(data, &bundle); err != nil {
		return nil, errBundleParse
	}

	return bundle, nil
}

func (s Store) decrypt(ctx context.Context, path, reason string) ([]byte, error) {
	if s.Prompt != nil {
		_, _ = fmt.Fprintf(s.Prompt, "touch your YubiKey to %s\n", reason)
	}

	var out bytes.Buffer
	// #nosec G204 -- s.Age is the age binary from NewDefaultStore and every argument is a path, never secret data.
	cmd := exec.CommandContext(ctx, s.Age, "-d", "-i", s.IdentityFile, path)
	cmd.Stdout = &out
	cmd.Stderr = os.Stdout

	if s.KillGroup {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = waitDelay
	}

	if err := cmd.Run(); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

func (s Store) encrypt(ctx context.Context, path string, value io.Reader) error {
	if err := os.MkdirAll(s.Dir, dirMode); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(s.Dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	if err := s.writeTemp(ctx, tmp, value); err != nil {
		_ = tmp.Close()
		return err
	}

	return os.Rename(tmp.Name(), path)
}

func (s Store) writeTemp(ctx context.Context, tmp *os.File, value io.Reader) error {
	if err := tmp.Chmod(fileMode); err != nil {
		return err
	}

	// #nosec G204 -- s.Age is the age binary from NewDefaultStore and every argument is a path, never secret data.
	cmd := exec.CommandContext(ctx, s.Age, "-e", "-R", s.RecipientsFile)
	cmd.Stdin = value
	cmd.Stdout = tmp
	cmd.Stderr = os.Stdout
	if err := cmd.Run(); err != nil {
		return err
	}

	if err := tmp.Sync(); err != nil {
		return err
	}

	return tmp.Close()
}

func (s Store) path(name string) string {
	return filepath.Join(s.Dir, name+suffix)
}

func (s Store) bundlePath() string {
	return filepath.Join(s.Dir, bundleFile)
}

func clearBundle(bundle map[string][]byte) {
	for name, value := range bundle {
		clear(value)
		delete(bundle, name)
	}
}

func checkName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("checking secret name %q: %w", name, ErrInvalidName)
	}

	return nil
}
