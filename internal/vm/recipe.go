package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tahardi/xena"
	"github.com/tahardi/xena/internal/config"
)

const (
	recipeVersion  = 1
	recipeFile     = "vm-recipe.json"
	prepareTmpl    = cloudInitDir + "/prepare-user-data.tmpl"
	prepareScript  = filesDir + "/prepare.sh"
	notRecorded    = "not recorded, rebuild with make vm-rebuild to record it"
	recipeUpToDate = "up to date"
	recipeUnknown  = "unknown"

	imageToolVersion = "0.0.0"
)

var ErrStale = errors.New("vm is out of date")

type Recipe struct {
	Version   int               `json:"version"`
	Parts     map[string]string `json:"parts"`
	Installed Installed         `json:"installed"`
}

type Installed struct {
	Xena       string `json:"xena"`
	Dotclaude  string `json:"dotclaude"`
	ClaudeCode string `json:"claude_code"`
}

func NewRecipe(c config.VM, interactiveKey, backupKey, carryKey string) (Recipe, error) {
	data := NewSeedData(c, "", "", "", "", time.Time{})
	data.ClaudeCodeVersion = imageToolVersion
	data.NpmVersion = imageToolVersion

	seed, err := RenderPrepareSeed(data)
	if err != nil {
		return Recipe{}, fmt.Errorf("making vm recipe: %w", err)
	}

	n := c.Network
	parts := map[string]string{
		"image":     preparedKey(c.Image.SHA256, seed.UserData),
		"disk":      hashValues(strconv.Itoa(c.DiskGiB)),
		"machine":   hashValues(strconv.Itoa(c.CPUs), strconv.Itoa(c.MemoryMiB)),
		"keys":      hashValues(interactiveKey, backupKey, carryKey),
		"git":       hashValues(c.Git.Name, c.Git.Email),
		"claude":    hashValues(c.ClaudeCodeVersion, c.NpmVersion),
		"dotclaude": hashValues(c.DotclaudeRef),
		"repos":     hashValues(c.Repos...),
		"network": hashValues(
			c.Name,
			n.Bridge,
			n.BridgeAddress,
			n.VMAddress,
			strconv.Itoa(n.Prefix),
			n.MAC,
			strconv.Itoa(c.ProxyPort),
		),
	}

	err = fs.WalkDir(xena.VMFiles, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == prepareTmpl || path == prepareScript {
			return err
		}

		content, err := fs.ReadFile(xena.VMFiles, path)
		if err != nil {
			return err
		}

		parts[path] = hashValues(string(content))

		return nil
	})
	if err != nil {
		return Recipe{}, fmt.Errorf("making vm recipe: %w", err)
	}

	installed := Installed{Xena: c.XenaVersion, Dotclaude: c.DotclaudeRef, ClaudeCode: c.ClaudeCodeVersion}

	return Recipe{Version: recipeVersion, Parts: parts, Installed: installed}, nil
}

func hashValues(values ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(values, "\n")))
	return hex.EncodeToString(sum[:])
}

func RecipePath() string {
	return filepath.Join(config.StateDir(), recipeFile)
}

func WriteRecipe(path string, r Recipe) error {
	content, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("writing vm recipe: %w", err)
	}

	if err = os.MkdirAll(filepath.Dir(path), privateDir); err != nil {
		return fmt.Errorf("writing vm recipe: %w", err)
	}

	if err = config.WriteAtomic(path, append(content, '\n'), privateFile); err != nil {
		return fmt.Errorf("writing vm recipe: %w", err)
	}

	return nil
}

func ReadRecipe(path string) (Recipe, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return Recipe{}, fmt.Errorf("reading vm recipe: %w", err)
	}

	var r Recipe
	if err = json.Unmarshal(content, &r); err != nil {
		return Recipe{}, fmt.Errorf("parsing vm recipe: %w", err)
	}

	return r, nil
}

func (m *Machine) Recipe() (Recipe, error) {
	keys, err := m.readTouchKeys()
	if err != nil {
		return Recipe{}, fmt.Errorf("reading ssh key: %w", err)
	}

	return NewRecipe(m.config, keys[0], keys[1], keys[2])
}

func (m *Machine) CheckRecipe(ctx context.Context) (RecipeCheck, error) {
	resolveErr := m.resolveDotclaude(ctx)
	if resolveErr != nil {
		m.logger.Warn("treating dotclaude as unchanged", "error", resolveErr)
	}

	unknown := RecipeCheck{Detail: recipeUnknown}

	want, err := m.Recipe()
	if err != nil {
		return unknown, fmt.Errorf("checking vm recipe: %w", err)
	}

	built, err := ReadRecipe(RecipePath())
	if errors.Is(err, fs.ErrNotExist) {
		return RecipeCheck{Detail: notRecorded, DotclaudeChecked: resolveErr == nil}, ErrStale
	}

	if err != nil {
		return unknown, fmt.Errorf("checking vm recipe: %w", err)
	}

	changes := Diff(built, want)
	if resolveErr != nil {
		changes = slices.DeleteFunc(changes, func(c Change) bool { return c.Part == "dotclaude" })
	}

	check := RecipeCheck{Detail: recipeUpToDate, Recorded: true, DotclaudeChecked: resolveErr == nil}
	if len(changes) == 0 {
		return check, nil
	}

	check.Detail = Describe(changes)
	check.Changes = changes

	return check, ErrStale
}
