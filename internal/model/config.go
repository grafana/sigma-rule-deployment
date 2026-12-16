package model

import (
	"fmt"

	"go.yaml.in/yaml/v4"
)

// GrafanaInstances holds one or more Grafana instance URLs.
// In YAML it can be specified as either a single string or a list of strings:
//
//	grafana_instance: "https://example.com"
//	# or
//	grafana_instance:
//	  - "https://example1.com"
//	  - "https://example2.com"
type GrafanaInstances []string

// UnmarshalYAML allows GrafanaInstances to be decoded from either a scalar or a sequence node.
func (g *GrafanaInstances) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind { //nolint:exhaustive // DocumentNode, MappingNode, AliasNode are invalid for this field and handled by the default case
	case yaml.ScalarNode:
		if value.Value == "" {
			*g = nil
			return nil
		}
		*g = GrafanaInstances{value.Value}
	case yaml.SequenceNode:
		var ss []string
		if err := value.Decode(&ss); err != nil {
			return err
		}
		*g = ss
	default:
		return fmt.Errorf("grafana_instance must be a string or list of strings")
	}
	return nil
}

// WithDefault returns g if non-empty, otherwise def.
func (g GrafanaInstances) WithDefault(def GrafanaInstances) GrafanaInstances {
	if len(g) > 0 {
		return g
	}
	return def
}

// FoldersConfig contains folder path configuration
type FoldersConfig struct {
	ConversionPath string `yaml:"conversion_path"`
	DeploymentPath string `yaml:"deployment_path"`
}

// DeploymentConfig contains deployment configuration
type DeploymentConfig struct {
	GrafanaInstance GrafanaInstances `yaml:"grafana_instance"`
	Timeout         string           `yaml:"timeout"`
}

// ConversionConfig contains only conversion configuration
type ConversionConfig struct {
	// Sigma conversion settings
	Target      string   `yaml:"target"`
	Format      string   `yaml:"format"`
	Unsupported *string  `yaml:"unsupported,omitempty"`
	FilePattern string   `yaml:"file_pattern"`
	Pipeline    []string `yaml:"pipelines"`
	// Templating settings
	// The fields to extract from the rule and store in the conversion file, so they will be available for the integration stage
	RequiredRuleFields []string `yaml:"required_rule_fields,omitempty"`
}

// IntegrationConfig contains only integration configuration
type IntegrationConfig struct {
	// Grafana instance settings
	FolderID string `yaml:"folder_id"`
	OrgID    int64  `yaml:"org_id"`
	// Data source settings
	// the data source type to use for the query, if unspecified, uses the conversion target
	DataSourceType string `yaml:"data_source_type,omitempty"`
	DataSource     string `yaml:"data_source"` // the UID of the data source
	// Grafana alerting settings
	RuleGroup  string `yaml:"rule_group"`
	TimeWindow string `yaml:"time_window"` // how far back each query looks
	Lookback   string `yaml:"lookback"`
	// How often the rule group is evaluated. When unset in the configuration and in defaults, it
	// follows time_window (see shared.EvaluationInterval)
	EvaluationInterval string `yaml:"evaluation_interval,omitempty"`
	// Name of a Grafana contact point to send notifications to directly, instead of notification policies.
	// Pointer so unset leaves existing notification_settings unchanged, while "" clears notification_settings.
	ContactPoint *string `yaml:"contact_point,omitempty"`
	// Use a sprintf format string to populate a bespoke query model
	// refID, datasource, query
	QueryModel string `yaml:"query_model,omitempty"`
	// Query testing settings
	// The boolean settings are pointers so that a configuration can explicitly set false to
	// override a true default; nil means "not set", and falls back to the default (then false)
	TestQueries                  *bool  `yaml:"test_queries,omitempty"`
	From                         string `yaml:"from"`
	To                           string `yaml:"to"`
	ShowLogLines                 *bool  `yaml:"show_log_lines,omitempty"`
	ShowSampleValues             *bool  `yaml:"show_sample_values,omitempty"`
	ContinueOnQueryTestingErrors *bool  `yaml:"continue_on_query_testing_errors,omitempty"`
	// Templating settings
	// A configuration's template_labels and template_annotations replace the defaults' entirely
	// when set (they are not merged key by key); set an empty map to remove the defaults
	TemplateLabels      map[string]string `yaml:"template_labels"`
	TemplateAnnotations map[string]string `yaml:"template_annotations"`
	TemplateAllRules    *bool             `yaml:"template_all_rules,omitempty"`
}

type ConfigBlock struct {
	Conversion  ConversionConfig  `yaml:"conversion"`
	Integration IntegrationConfig `yaml:"integration"`
	Deployment  DeploymentConfig  `yaml:"deployment"`
}

type NamedConfigBlock struct {
	Name        string `yaml:"name"`
	ConfigBlock `yaml:",inline"`
}

type Configuration struct {
	Version        int                `yaml:"version"`
	Folders        FoldersConfig      `yaml:"folders"`
	Defaults       ConfigBlock        `yaml:"defaults"`
	Configurations []NamedConfigBlock `yaml:"configurations"`
}
