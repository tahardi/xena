package backup

import (
	"fmt"

	"github.com/tahardi/xena/internal/config"
)

const CurrentVersion = 1

type Config struct {
	Version int    `yaml:"version"`
	Mount   string `yaml:"mount"`
}

func LoadConfig(path string) (Config, error) {
	cfg, err := config.Load[Config](path, CurrentVersion, nil)
	if err != nil {
		return Config{}, fmt.Errorf("loading backup config: %w", err)
	}

	return cfg, nil
}
