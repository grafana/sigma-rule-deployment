//nolint:revive
package shared

import (
	"fmt"
	"path/filepath"

	"github.com/grafana/sigma-rule-deployment/internal/model"
	"go.yaml.in/yaml/v4"
)

// LoadConfigFromFile reads a YAML configuration file and returns a Configuration.
// The configPath is cleaned using filepath.Clean before reading.
func LoadConfigFromFile(configPath string) (model.Configuration, error) {
	configPath = filepath.Clean(configPath)

	configContent, err := ReadLocalFile(configPath)
	if err != nil {
		return model.Configuration{}, fmt.Errorf("error reading config file: %w", err)
	}

	var config model.Configuration
	if err := yaml.Unmarshal([]byte(configContent), &config); err != nil {
		return model.Configuration{}, fmt.Errorf("error unmarshalling config file: %w", err)
	}

	if config.Version != 2 {
		return model.Configuration{}, fmt.Errorf("unsupported config version %d: only version 2 is supported", config.Version)
	}

	return config, nil
}

// EvaluationInterval returns how often a configuration's rule group is evaluated. An explicit
// evaluation_interval (in the configuration, then in defaults) wins. When none is set, the interval
// follows time_window with the same precedence, then falls back to 5m. This keeps configurations
// that only set time_window evaluating at the same frequency as their query window.
func EvaluationInterval(cfg, defaults model.IntegrationConfig) string {
	if interval := GetConfigValue(cfg.EvaluationInterval, defaults.EvaluationInterval, ""); interval != "" {
		return interval
	}
	return GetConfigValue(cfg.TimeWindow, defaults.TimeWindow, "5m")
}
