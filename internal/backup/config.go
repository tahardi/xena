package backup

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/tahardi/xena/internal/config"
)

const CurrentVersion = 1

var ErrInvalidMount = errors.New("mount is not set to an absolute path")

type Config struct {
	Version int    `json:"version" yaml:"version"`
	Mount   string `json:"mount"   yaml:"mount"`
}

func LoadConfig(path string) (Config, error) {
	cfg, err := config.Load[Config](path, CurrentVersion, nil)
	if err != nil {
		return Config{}, fmt.Errorf("loading backup config: %w", err)
	}

	if !filepath.IsAbs(cfg.Mount) {
		return Config{}, fmt.Errorf("loading backup config %s: %w", path, ErrInvalidMount)
	}

	return cfg, nil
}
