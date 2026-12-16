//nolint:revive
package shared

import (
	"os"
	"testing"

	"github.com/grafana/sigma-rule-deployment/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	f, err := os.CreateTemp(".", "test_config_*.yml")
	require.NoError(t, err)
	t.Cleanup(func() { os.Remove(f.Name()) })
	_, err = f.WriteString(content)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	return f.Name()
}

func TestLoadConfigFromFile_ValidV2(t *testing.T) {
	path := writeConfigFile(t, "version: 2\n")
	cfg, err := LoadConfigFromFile(path)
	require.NoError(t, err)
	assert.Equal(t, 2, cfg.Version)
}

func TestLoadConfigFromFile_MissingVersion(t *testing.T) {
	path := writeConfigFile(t, "folders:\n  conversion_path: conversions\n")
	_, err := LoadConfigFromFile(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "only version 2 is supported")
}

func TestLoadConfigFromFile_WrongVersion(t *testing.T) {
	for _, v := range []string{"0", "1", "3"} {
		path := writeConfigFile(t, "version: "+v+"\n")
		_, err := LoadConfigFromFile(path)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "only version 2 is supported")
	}
}

func TestLoadConfigFromFile_BooleanSettingsDistinguishUnsetFromFalse(t *testing.T) {
	path := writeConfigFile(t, `version: 2
defaults:
  integration:
    test_queries: true
configurations:
  - name: explicit_false
    integration:
      test_queries: false
      template_all_rules: false
  - name: unset
`)
	cfg, err := LoadConfigFromFile(path)
	require.NoError(t, err)
	require.Len(t, cfg.Configurations, 2)

	require.NotNil(t, cfg.Defaults.Integration.TestQueries)
	assert.True(t, *cfg.Defaults.Integration.TestQueries)

	explicit := cfg.Configurations[0].Integration
	require.NotNil(t, explicit.TestQueries)
	assert.False(t, *explicit.TestQueries)
	require.NotNil(t, explicit.TemplateAllRules)
	assert.False(t, *explicit.TemplateAllRules)

	unset := cfg.Configurations[1].Integration
	assert.Nil(t, unset.TestQueries)
	assert.Nil(t, unset.ShowLogLines)
	assert.Nil(t, unset.ContinueOnQueryTestingErrors)
}

func TestLoadConfigFromFile_Unsupported(t *testing.T) {
	path := writeConfigFile(t, "version: 2\ndefaults:\n  conversion:\n    unsupported: skip\nconfigurations:\n  - name: a\n    conversion:\n      unsupported: fail\n  - name: b\n")
	cfg, err := LoadConfigFromFile(path)
	require.NoError(t, err)
	require.NotNil(t, cfg.Defaults.Conversion.Unsupported)
	assert.Equal(t, "skip", *cfg.Defaults.Conversion.Unsupported)
	require.NotNil(t, cfg.Configurations[0].Conversion.Unsupported)
	assert.Equal(t, "fail", *cfg.Configurations[0].Conversion.Unsupported)
	assert.Nil(t, cfg.Configurations[1].Conversion.Unsupported)
}

func TestLoadConfigFromFile_EmptyTemplateMapIsNotNil(t *testing.T) {
	// An explicitly empty map must stay distinguishable from an unset one, as it replaces the defaults' map
	path := writeConfigFile(t, "version: 2\nconfigurations:\n  - name: empty\n    integration:\n      template_labels: {}\n  - name: unset\n")
	cfg, err := LoadConfigFromFile(path)
	require.NoError(t, err)
	assert.NotNil(t, cfg.Configurations[0].Integration.TemplateLabels)
	assert.Empty(t, cfg.Configurations[0].Integration.TemplateLabels)
	assert.Nil(t, cfg.Configurations[1].Integration.TemplateLabels)
}

func TestLoadConfigFromFile_ContactPoint(t *testing.T) {
	path := writeConfigFile(t, `version: 2
defaults:
  integration:
    contact_point: default-receiver
configurations:
  - name: override
    integration:
      contact_point: custom-receiver
  - name: clear
    integration:
      contact_point: ""
  - name: inherit
`)
	cfg, err := LoadConfigFromFile(path)
	require.NoError(t, err)
	require.Len(t, cfg.Configurations, 3)

	require.NotNil(t, cfg.Defaults.Integration.ContactPoint)
	assert.Equal(t, "default-receiver", *cfg.Defaults.Integration.ContactPoint)

	require.NotNil(t, cfg.Configurations[0].Integration.ContactPoint)
	assert.Equal(t, "custom-receiver", *cfg.Configurations[0].Integration.ContactPoint)

	require.NotNil(t, cfg.Configurations[1].Integration.ContactPoint)
	assert.Empty(t, *cfg.Configurations[1].Integration.ContactPoint)

	assert.Nil(t, cfg.Configurations[2].Integration.ContactPoint)
}

func TestEvaluationInterval(t *testing.T) {
	tests := []struct {
		name     string
		cfg      model.IntegrationConfig
		defaults model.IntegrationConfig
		want     string
	}{
		{"nothing set", model.IntegrationConfig{}, model.IntegrationConfig{}, "5m"},
		{"default time_window", model.IntegrationConfig{}, model.IntegrationConfig{TimeWindow: "1h"}, "1h"},
		{"configuration time_window beats default time_window", model.IntegrationConfig{TimeWindow: "30m"}, model.IntegrationConfig{TimeWindow: "1h"}, "30m"},
		{"evaluation_interval beats time_window", model.IntegrationConfig{TimeWindow: "30m", EvaluationInterval: "5m"}, model.IntegrationConfig{}, "5m"},
		{"default evaluation_interval beats configuration time_window", model.IntegrationConfig{TimeWindow: "30m"}, model.IntegrationConfig{EvaluationInterval: "1m"}, "1m"},
		{"configuration evaluation_interval beats default", model.IntegrationConfig{EvaluationInterval: "10m"}, model.IntegrationConfig{EvaluationInterval: "1m"}, "10m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, EvaluationInterval(tt.cfg, tt.defaults))
		})
	}
}
