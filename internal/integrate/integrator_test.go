package integrate

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/grafana/sigma-rule-deployment/internal/model"
	"github.com/grafana/sigma-rule-deployment/shared"
	prommodel "github.com/prometheus/common/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertToAlert(t *testing.T) {
	tests := []struct {
		name                     string
		queries                  []string
		rule                     *model.ProvisionedAlertRule
		titles                   string
		convConfig               model.NamedConfigBlock
		integratorConfig         model.IntegrationConfig
		convObject               model.ConversionOutput
		wantQueryText            string
		wantDuration             model.Duration
		wantUnchanged            bool
		wantError                bool
		wantLabels               map[string]string
		wantAnnotations          map[string]string
		wantCombinerExpression   string
		wantNotificationSettings *model.AlertRuleNotificationSettings
	}{
		{
			name:    "value_count correlation metric query is not wrapped",
			queries: []string{testValueCountMetricQuery},
			titles:  "GitHub Repository Zip Download Threshold by Actor",
			rule:    &model.ProvisionedAlertRule{UID: "9e2532c1"},
			convConfig: model.NamedConfigBlock{
				Name: "github_audits_5m",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: testLokiTarget},
					Integration: model.IntegrationConfig{DataSource: testGrafanaCloudLogsDS, RuleGroup: "github-audits-5m", TimeWindow: "5m"},
				},
			},
			wantQueryText: "count without (event_repo) (sum by (event_actor, event_repo)",
			wantDuration:  model.Duration(300 * time.Second),
			wantError:     false,
		},
		{
			name:    "unset time window matches default evaluation interval",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Default Time Window",
			rule:    &model.ProvisionedAlertRule{UID: "default-window"},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Default"},
				},
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:  model.Duration(5 * time.Minute),
		},
		{
			name:    "valid new loki query",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Alert Rule 1",
			rule: &model.ProvisionedAlertRule{
				UID: "5c1c217a",
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
				},
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:  model.Duration(300 * time.Second),
			wantError:     false,
		},
		{
			name:    "valid ES query",
			queries: []string{`from * | where eventSource=="kms.amazonaws.com" and eventName=="CreateGrant"`},
			titles:  "Alert Rule 2",
			rule: &model.ProvisionedAlertRule{
				UID: "3bb06d82",
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "esql"},
					Integration: model.IntegrationConfig{DataSource: "my_es_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m", DataSourceType: "elasticsearch"},
				},
			},
			wantQueryText: `from * | where eventSource==\"kms.amazonaws.com\" and eventName==\"CreateGrant\"`,
			wantDuration:  model.Duration(300 * time.Second),
			wantError:     false,
		},
		{
			name:    "invalid time window",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Alert Rule 3",
			rule: &model.ProvisionedAlertRule{
				UID: "5c1c217a",
			},
			convConfig: model.NamedConfigBlock{
				ConfigBlock: model.ConfigBlock{
					Integration: model.IntegrationConfig{TimeWindow: "1y"},
				},
			},
			wantDuration: 0, // invalid time window, expect no value
			wantError:    true,
		},
		{
			name:    "invalid time window",
			queries: []string{"{job=`.+`} | json | test=`true`", "sum(count_over_time({job=`.+`} | json | test=`false`[$__auto]))"},
			titles:  "Alert Rule 4 & Alert Rule 5",
			rule: &model.ProvisionedAlertRule{
				UID: "f4c34eae-c7c3-4891-8965-08a01e8286b8",
			},
			convConfig: model.NamedConfigBlock{
				ConfigBlock: model.ConfigBlock{
					Integration: model.IntegrationConfig{TimeWindow: "1y"},
				},
			},
			wantDuration: 0, // invalid time window, expect no value
			wantError:    true,
		},
		{
			name:    "multiple queries use math combiner",
			queries: []string{"{job=`.+`} | json | test=`true`", "{job=`.+`} | json | test=`false`"},
			titles:  "Multiple Query Test",
			rule: &model.ProvisionedAlertRule{
				UID: "multi-test",
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "test_ds", RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
				},
			},
			wantQueryText:          "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:           model.Duration(5 * time.Minute),
			wantCombinerExpression: `"expression":"${A0}+${A1}"`,
		},
		{
			name:    "skip unchanged queries",
			queries: []string{`{job=".+"} | json | test="true"`},
			titles:  "New Alert Rule Title", // This should be ignored
			rule: &model.ProvisionedAlertRule{
				UID:   "5c1c217a",
				Title: "Unchanged Alert Rule",
				Data: []model.AlertQuery{
					{
						Model: json.RawMessage(`{"refId":"A0","datasource":{"type":"loki","uid":"nil"},"hide":false,"expr":"sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))","queryType":"instant","editorMode":"code"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"B","hide":false,"type":"math","datasource":{"uid":"__expr__","type":"__expr__"},"expression":"${A0}"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"C","hide":false,"type":"threshold","datasource":{"uid":"__expr__","type":"__expr__"},"conditions":[{"type":"query","evaluator":{"params":[0],"type":"gt"},"operator":{"type":"and"},"query":{"params":["C"]},"reducer":{"params":[],"type":"last"}}],"expression":"B"}`),
					},
				},
			},
			wantUnchanged: true,
		},
		{
			name:    "process changed queries",
			queries: []string{`{job=".+"} | json | test="true"`},
			titles:  "New Alert Rule Title", // This should *not* be ignored
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every Minute", TimeWindow: "1m"},
				},
			},
			rule: &model.ProvisionedAlertRule{
				UID:   "5c1c217a",
				Title: "Unchanged Alert Rule",
				Data: []model.AlertQuery{
					{
						// old query, which doesn't match the new query
						Model: json.RawMessage(`{"refId":"A0","datasource":{"type":"loki","uid":"nil"},"hide":false,"expr":"sum(count_over_time({old_job=\".+\"} | logfmt | test=\"old_query\"[$__auto]))","queryType":"instant","editorMode":"code"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"B","hide":false,"type":"reduce","datasource":{"uid":"__expr__","type":"__expr__"},"conditions":[{"type":"query","evaluator":{"params":[],"type":"gt"},"operator":{"type":"and"},"query":{"params":["B"]},"reducer":{"params":[],"type":"last"}}],"reducer":"last","expression":"A0"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"C","hide":false,"type":"threshold","datasource":{"uid":"__expr__","type":"__expr__"},"conditions":[{"type":"query","evaluator":{"params":[0],"type":"gt"},"operator":{"type":"and"},"query":{"params":["C"]},"reducer":{"params":[],"type":"last"}}],"expression":"B"}`),
					},
				},
			},
			wantDuration:  model.Duration(1 * time.Minute),
			wantUnchanged: false,
		},
		{
			name:    "valid query with a custom query model",
			queries: []string{"DO MY QUERY"},
			titles:  "Alert Rule 7",
			rule: &model.ProvisionedAlertRule{
				UID: "5c1c217a",
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "custom"},
					Integration: model.IntegrationConfig{DataSource: "my_custom_data_source", RuleGroup: "Every Hour", TimeWindow: "1h", QueryModel: `{"refId":"%s","datasource":{"type":"custom","uid":"%s"},"queryString":"(%s)"}`},
				},
			},
			wantQueryText: "(DO MY QUERY)",
			wantDuration:  model.Duration(1 * time.Hour),
			wantError:     false,
		},
		{
			name:    "valid query with a generic query model",
			queries: []string{"DO MY QUERY"},
			titles:  "Alert Rule 8",
			rule: &model.ProvisionedAlertRule{
				UID: "5c1c217a",
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "generic"},
					Integration: model.IntegrationConfig{DataSource: "generic_uid", RuleGroup: "Every 30 Minutes", TimeWindow: "30m"},
				},
			},
			wantQueryText: `"DO MY QUERY"`,
			wantDuration:  model.Duration(30 * time.Minute),
			wantError:     false,
		},
		{
			name:    "evaluation interval does not change the query time window",
			queries: []string{"DO MY QUERY"},
			titles:  "Alert Rule with evaluation interval",
			rule:    &model.ProvisionedAlertRule{UID: "9d3e4f10"},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "generic"},
					Integration: model.IntegrationConfig{DataSource: "generic_uid", RuleGroup: "Every 1 Minute", TimeWindow: "30m", EvaluationInterval: "1m"},
				},
			},
			wantQueryText: `"DO MY QUERY"`,
			wantDuration:  model.Duration(30 * time.Minute),
			wantError:     false,
		},
		{
			name:    "evaluation interval longer than the time window is allowed",
			queries: []string{"DO MY QUERY"},
			titles:  "Alert Rule with sparse evaluation",
			rule:    &model.ProvisionedAlertRule{UID: "9d3e4f11"},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "generic"},
					Integration: model.IntegrationConfig{DataSource: "generic_uid", RuleGroup: "Every 1 Hour", TimeWindow: "5m", EvaluationInterval: "1h"},
				},
			},
			wantQueryText: `"DO MY QUERY"`,
			wantDuration:  model.Duration(5 * time.Minute),
			wantError:     false,
		},
		{
			name:    "invalid evaluation interval",
			queries: []string{"DO MY QUERY"},
			titles:  "Alert Rule with bad interval",
			rule:    &model.ProvisionedAlertRule{UID: "9d3e4f12"},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "generic"},
					Integration: model.IntegrationConfig{DataSource: "generic_uid", RuleGroup: "g", EvaluationInterval: "soon"},
				},
			},
			wantError: true,
		},
		{
			name:    "sub-second evaluation interval",
			queries: []string{"DO MY QUERY"},
			titles:  "Alert Rule with sub-second interval",
			rule:    &model.ProvisionedAlertRule{UID: "9d3e4f14"},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "generic"},
					Integration: model.IntegrationConfig{DataSource: "generic_uid", RuleGroup: "g", EvaluationInterval: "500ms"},
				},
			},
			wantError: true,
		},
		{
			name:    "zero evaluation interval",
			queries: []string{"DO MY QUERY"},
			titles:  "Alert Rule with zero interval",
			rule:    &model.ProvisionedAlertRule{UID: "9d3e4f13"},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "generic"},
					Integration: model.IntegrationConfig{DataSource: "generic_uid", RuleGroup: "g", EvaluationInterval: "0s"},
				},
			},
			wantError: true,
		},
		{
			name:    "valid query with lookback",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Alert Rule with Lookback",
			rule: &model.ProvisionedAlertRule{
				UID: "5c1c217a",
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m", Lookback: "2m"},
				},
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:  model.Duration(7 * time.Minute), // 5m + 2m lookback = 7m
			wantError:     false,
		},
		{
			name:    "template annotations and labels",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Template Rule",
			rule: &model.ProvisionedAlertRule{
				UID: "",
			},
			convObject: model.ConversionOutput{
				InputFile: "test_sigma_rule.yml",
				Rules: []model.SigmaRule{
					{
						Title:     "A non-title case title",
						Level:     "high",
						Logsource: model.SigmaLogsource{Product: "okta", Service: "okta"},
						Author:    "John Doe",
					},
				},
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
				},
			},
			integratorConfig: model.IntegrationConfig{
				TemplateLabels: map[string]string{
					"Level":   "{{.Level}}",
					"Product": "{{.Logsource.Product}}",
					"Service": "{{.Logsource.Service}}",
				},
				TemplateAnnotations: map[string]string{
					"Author":      "{{.Author}}",
					"summary":     "{{title .Title }}",
					"runbook_url": "https://my.runbook.url/{{ replaceAll .Title ` ` `_` }}",
				},
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:  model.Duration(300 * time.Second),
			wantError:     false,
			wantLabels: map[string]string{
				"Level":   "high",
				"Product": "okta",
				"Service": "okta",
			},
			wantAnnotations: map[string]string{
				"Author":             "John Doe",
				"ConversionFile":     "test_conversion_file.json",
				"DeploymentFile":     "test_integrate_file.json",
				"LogSourceType":      "loki",
				"LogSourceUid":       "my_data_source",
				"Lookback":           "0s",
				"Query":              "{job=`.+`} | json | test=`true`",
				"SigmaRule":          "test_sigma_rule.yml",
				"SigmaConfiguration": "conv",
				"TimeWindow":         "5m",
				"summary":            "A Non-Title Case Title",
				"runbook_url":        "https://my.runbook.url/A_non-title_case_title",
			},
		},
		{
			name:    "highest level template with all rules",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Correlation Rule",
			rule: &model.ProvisionedAlertRule{
				UID: "",
			},
			convObject: model.ConversionOutput{
				InputFile: "test_sigma_rule.yml",
				Rules: []model.SigmaRule{
					{Level: "low"},
					{Level: "critical"},
					{Level: "medium"},
				},
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
				},
			},
			integratorConfig: model.IntegrationConfig{
				TemplateLabels: map[string]string{
					"Level": "{{ highestLevel . }}",
				},
				TemplateAnnotations: map[string]string{
					"severity": "{{ highestLevel . }}",
				},
				TemplateAllRules: new(true),
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:  model.Duration(300 * time.Second),
			wantError:     false,
			wantLabels: map[string]string{
				"Level": "critical",
			},
			wantAnnotations: map[string]string{
				"ConversionFile":     "test_conversion_file.json",
				"DeploymentFile":     "test_integrate_file.json",
				"LogSourceType":      "loki",
				"LogSourceUid":       "my_data_source",
				"Lookback":           "0s",
				"Query":              "{job=`.+`} | json | test=`true`",
				"SigmaRule":          "test_sigma_rule.yml",
				"SigmaConfiguration": "conv",
				"TimeWindow":         "5m",
				"severity":           "critical",
			},
		},
		{
			name:    "highest level label without all rules",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Correlation Rule",
			rule: &model.ProvisionedAlertRule{
				UID: "",
			},
			convObject: model.ConversionOutput{
				Rules: []model.SigmaRule{
					{Level: "low"},
					{Level: "critical"},
				},
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
				},
			},
			integratorConfig: model.IntegrationConfig{
				TemplateLabels: map[string]string{
					"Level": "{{ highestLevel . }}",
				},
				TemplateAllRules: new(false),
			},
			wantError: true,
		},
		{
			name:    "highest level annotation without all rules",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Correlation Rule",
			rule: &model.ProvisionedAlertRule{
				UID: "",
			},
			convObject: model.ConversionOutput{
				Rules: []model.SigmaRule{
					{Level: "low"},
					{Level: "critical"},
				},
			},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
				},
			},
			integratorConfig: model.IntegrationConfig{
				TemplateAnnotations: map[string]string{
					"severity": "{{ highestLevel . }}",
				},
				TemplateAllRules: new(false),
			},
			wantError: true,
		},
		{
			name:    "time window and lookback accept a day unit",
			queries: []string{"{job=`.+`} | json | test=`true`"},
			titles:  "Days",
			rule:    &model.ProvisionedAlertRule{UID: ""},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Daily", TimeWindow: "1d", Lookback: "1h"},
				},
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:  model.Duration(25 * time.Hour),
		},
		{
			name:       "per-config template_all_rules false overrides default true",
			queries:    []string{"{job=`.+`} | json | test=`true`"},
			titles:     "Template All Rules Override",
			rule:       &model.ProvisionedAlertRule{UID: ""},
			convObject: model.ConversionOutput{InputFile: "test_sigma_rule.yml", Rules: []model.SigmaRule{{Level: "low"}, {Level: "critical"}}},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m",
						// Only the first rule is available to the templates, so .Level works on a single rule
						TemplateLabels:   map[string]string{"Level": "{{ .Level }}"},
						TemplateAllRules: new(false),
					},
				},
			},
			integratorConfig: model.IntegrationConfig{TemplateAllRules: new(true)},
			wantQueryText:    "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:     model.Duration(300 * time.Second),
			wantLabels:       map[string]string{"Level": "low"},
		},
		{
			name:       "per-config template_labels replace the default labels rather than merging",
			queries:    []string{"{job=`.+`} | json | test=`true`"},
			titles:     "Template Labels Replace",
			rule:       &model.ProvisionedAlertRule{UID: ""},
			convObject: model.ConversionOutput{InputFile: "test_sigma_rule.yml", Rules: []model.SigmaRule{{Level: "low"}}},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m",
						TemplateLabels: map[string]string{"Team": "blue"},
					},
				},
			},
			integratorConfig: model.IntegrationConfig{
				TemplateLabels: map[string]string{"Level": "{{ .Level }}", "Team": "default"},
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:  model.Duration(300 * time.Second),
			wantLabels:    map[string]string{"Team": "blue"},
		},
		{
			name:       "contact_point set on configuration sets notification_settings receiver",
			queries:    []string{"{job=`.+`} | json | test=`true`"},
			titles:     "Contact Point Per Config",
			rule:       &model.ProvisionedAlertRule{UID: ""},
			convObject: model.ConversionOutput{InputFile: "test_sigma_rule.yml", Rules: []model.SigmaRule{{Level: "medium"}}},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:   "my_data_source",
						RuleGroup:    "Every 5 Minutes",
						TimeWindow:   "5m",
						ContactPoint: new("security-slack"),
					},
				},
			},
			wantQueryText:            "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:             model.Duration(300 * time.Second),
			wantNotificationSettings: &model.AlertRuleNotificationSettings{Receiver: "security-slack"},
		},
		{
			name:       "contact_point inherited from defaults.integration",
			queries:    []string{"{job=`.+`} | json | test=`true`"},
			titles:     "Contact Point From Defaults",
			rule:       &model.ProvisionedAlertRule{UID: ""},
			convObject: model.ConversionOutput{InputFile: "test_sigma_rule.yml", Rules: []model.SigmaRule{{Level: "medium"}}},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
				},
			},
			integratorConfig:         model.IntegrationConfig{ContactPoint: new("default-receiver")},
			wantQueryText:            "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:             model.Duration(300 * time.Second),
			wantNotificationSettings: &model.AlertRuleNotificationSettings{Receiver: "default-receiver"},
		},
		{
			name:       "per-config contact_point overrides default",
			queries:    []string{"{job=`.+`} | json | test=`true`"},
			titles:     "Contact Point Override",
			rule:       &model.ProvisionedAlertRule{UID: ""},
			convObject: model.ConversionOutput{InputFile: "test_sigma_rule.yml", Rules: []model.SigmaRule{{Level: "medium"}}},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:   "my_data_source",
						RuleGroup:    "Every 5 Minutes",
						TimeWindow:   "5m",
						ContactPoint: new("custom-receiver"),
					},
				},
			},
			integratorConfig:         model.IntegrationConfig{ContactPoint: new("default-receiver")},
			wantQueryText:            "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:             model.Duration(300 * time.Second),
			wantNotificationSettings: &model.AlertRuleNotificationSettings{Receiver: "custom-receiver"},
		},
		{
			name:       "empty contact_point clears default and falls back to notification policies",
			queries:    []string{"{job=`.+`} | json | test=`true`"},
			titles:     "Contact Point Cleared",
			rule:       &model.ProvisionedAlertRule{UID: ""},
			convObject: model.ConversionOutput{InputFile: "test_sigma_rule.yml", Rules: []model.SigmaRule{{Level: "medium"}}},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:   "my_data_source",
						RuleGroup:    "Every 5 Minutes",
						TimeWindow:   "5m",
						ContactPoint: new(""),
					},
				},
			},
			integratorConfig:         model.IntegrationConfig{ContactPoint: new("default-receiver")},
			wantQueryText:            "sum(count_over_time({job=`.+`} | json | test=`true`[$__auto]))",
			wantDuration:             model.Duration(300 * time.Second),
			wantNotificationSettings: nil,
		},
		{
			name:    "skip unchanged queries when contact_point matches receiver despite extra notification settings",
			queries: []string{`{job=".+"} | json | test="true"`},
			titles:  "New Alert Rule Title",
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Integration: model.IntegrationConfig{ContactPoint: new("security-slack")},
				},
			},
			rule: &model.ProvisionedAlertRule{
				UID:   "5c1c217a",
				Title: "Unchanged Alert Rule",
				NotificationSettings: &model.AlertRuleNotificationSettings{
					Receiver:          "security-slack",
					GroupBy:           []string{"alertname", "grafana_folder"},
					RepeatInterval:    new(prommodel.Duration(4 * time.Hour)),
					MuteTimeIntervals: []string{"Weekends"},
				},
				Data: []model.AlertQuery{
					{
						Model: json.RawMessage(`{"refId":"A0","datasource":{"type":"loki","uid":"nil"},"hide":false,"expr":"sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))","queryType":"instant","editorMode":"code"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"B","hide":false,"type":"math","datasource":{"uid":"__expr__","type":"__expr__"},"expression":"${A0}"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"C","hide":false,"type":"threshold","datasource":{"uid":"__expr__","type":"__expr__"},"conditions":[{"type":"query","evaluator":{"params":[0],"type":"gt"},"operator":{"type":"and"},"query":{"params":["C"]},"reducer":{"params":[],"type":"last"}}],"expression":"B"}`),
					},
				},
			},
			wantUnchanged: true,
			wantNotificationSettings: &model.AlertRuleNotificationSettings{
				Receiver:          "security-slack",
				GroupBy:           []string{"alertname", "grafana_folder"},
				RepeatInterval:    new(prommodel.Duration(4 * time.Hour)),
				MuteTimeIntervals: []string{"Weekends"},
			},
		},
		{
			name:    "skip unchanged queries and keep existing notification_settings when contact_point is unset",
			queries: []string{`{job=".+"} | json | test="true"`},
			titles:  "New Alert Rule Title",
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource: "nil",
						RuleGroup:  "Every 5 Minutes",
						TimeWindow: "5m",
					},
				},
			},
			rule: &model.ProvisionedAlertRule{
				UID:   "5c1c217a",
				Title: "Unchanged Alert Rule",
				NotificationSettings: &model.AlertRuleNotificationSettings{
					Receiver:       "oncall",
					GroupBy:        []string{"alertname"},
					RepeatInterval: new(prommodel.Duration(4 * time.Hour)),
				},
				Data: []model.AlertQuery{
					{
						Model: json.RawMessage(`{"refId":"A0","datasource":{"type":"loki","uid":"nil"},"hide":false,"expr":"sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))","queryType":"instant","editorMode":"code"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"B","hide":false,"type":"math","datasource":{"uid":"__expr__","type":"__expr__"},"expression":"${A0}"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"C","hide":false,"type":"threshold","datasource":{"uid":"__expr__","type":"__expr__"},"conditions":[{"type":"query","evaluator":{"params":[0],"type":"gt"},"operator":{"type":"and"},"query":{"params":["C"]},"reducer":{"params":[],"type":"last"}}],"expression":"B"}`),
					},
				},
			},
			wantUnchanged: true,
			wantNotificationSettings: &model.AlertRuleNotificationSettings{
				Receiver:       "oncall",
				GroupBy:        []string{"alertname"},
				RepeatInterval: new(prommodel.Duration(4 * time.Hour)),
			},
		},
		{
			name:    "preserve existing notification_settings when queries change and contact_point is unset",
			queries: []string{"{job=`.+`} | json | test=`updated`"},
			titles:  "Query Updated Rule",
			rule: &model.ProvisionedAlertRule{
				UID: "5c1c217a",
				NotificationSettings: &model.AlertRuleNotificationSettings{
					Receiver:          "oncall",
					GroupBy:           []string{"alertname"},
					RepeatInterval:    new(prommodel.Duration(4 * time.Hour)),
					MuteTimeIntervals: []string{"Maintenance"},
				},
			},
			convObject: model.ConversionOutput{InputFile: "test_sigma_rule.yml", Rules: []model.SigmaRule{{Level: "medium"}}},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "my_data_source", RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
				},
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`updated`[$__auto]))",
			wantDuration:  model.Duration(300 * time.Second),
			wantNotificationSettings: &model.AlertRuleNotificationSettings{
				Receiver:          "oncall",
				GroupBy:           []string{"alertname"},
				RepeatInterval:    new(prommodel.Duration(4 * time.Hour)),
				MuteTimeIntervals: []string{"Maintenance"},
			},
		},
		{
			name:    "preserve extra notification_settings when queries change and contact_point matches",
			queries: []string{"{job=`.+`} | json | test=`updated`"},
			titles:  "Query Updated With Matching Contact Point",
			rule: &model.ProvisionedAlertRule{
				UID: "5c1c217a",
				NotificationSettings: &model.AlertRuleNotificationSettings{
					Receiver:          "oncall",
					GroupBy:           []string{"alertname"},
					RepeatInterval:    new(prommodel.Duration(4 * time.Hour)),
					MuteTimeIntervals: []string{"Maintenance"},
				},
			},
			convObject: model.ConversionOutput{InputFile: "test_sigma_rule.yml", Rules: []model.SigmaRule{{Level: "medium"}}},
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:   "my_data_source",
						RuleGroup:    "Every 5 Minutes",
						TimeWindow:   "5m",
						ContactPoint: new("oncall"),
					},
				},
			},
			wantQueryText: "sum(count_over_time({job=`.+`} | json | test=`updated`[$__auto]))",
			wantDuration:  model.Duration(300 * time.Second),
			wantNotificationSettings: &model.AlertRuleNotificationSettings{
				Receiver:          "oncall",
				GroupBy:           []string{"alertname"},
				RepeatInterval:    new(prommodel.Duration(4 * time.Hour)),
				MuteTimeIntervals: []string{"Maintenance"},
			},
		},
		{
			name:    "update receiver and preserve extra notification_settings when contact_point changes",
			queries: []string{`{job=".+"} | json | test="true"`},
			titles:  "Updated Contact Point Rule",
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:   "nil",
						RuleGroup:    "Every 5 Minutes",
						TimeWindow:   "5m",
						ContactPoint: new("new-receiver"),
					},
				},
			},
			rule: &model.ProvisionedAlertRule{
				UID:   "5c1c217a",
				Title: "Old Alert Rule",
				NotificationSettings: &model.AlertRuleNotificationSettings{
					Receiver:          "old-receiver",
					GroupBy:           []string{"alertname", "grafana_folder"},
					RepeatInterval:    new(prommodel.Duration(4 * time.Hour)),
					MuteTimeIntervals: []string{"Weekends"},
				},
				Data: []model.AlertQuery{
					{
						Model: json.RawMessage(`{"refId":"A0","datasource":{"type":"loki","uid":"nil"},"hide":false,"expr":"sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))","queryType":"instant","editorMode":"code"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"B","hide":false,"type":"math","datasource":{"uid":"__expr__","type":"__expr__"},"expression":"${A0}"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"C","hide":false,"type":"threshold","datasource":{"uid":"__expr__","type":"__expr__"},"conditions":[{"type":"query","evaluator":{"params":[0],"type":"gt"},"operator":{"type":"and"},"query":{"params":["C"]},"reducer":{"params":[],"type":"last"}}],"expression":"B"}`),
					},
				},
			},
			wantQueryText: `sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))`,
			wantDuration:  model.Duration(5 * time.Minute),
			wantNotificationSettings: &model.AlertRuleNotificationSettings{
				Receiver:          "new-receiver",
				GroupBy:           []string{"alertname", "grafana_folder"},
				RepeatInterval:    new(prommodel.Duration(4 * time.Hour)),
				MuteTimeIntervals: []string{"Weekends"},
			},
		},
		{
			name:    "clear existing notification_settings when contact_point is explicitly empty",
			queries: []string{`{job=".+"} | json | test="true"`},
			titles:  "Cleared Contact Point Rule",
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:   "nil",
						RuleGroup:    "Every 5 Minutes",
						TimeWindow:   "5m",
						ContactPoint: new(""),
					},
				},
			},
			rule: &model.ProvisionedAlertRule{
				UID:   "5c1c217a",
				Title: "Old Alert Rule",
				NotificationSettings: &model.AlertRuleNotificationSettings{
					Receiver: "old-receiver",
					GroupBy:  []string{"alertname"},
				},
				Data: []model.AlertQuery{
					{
						Model: json.RawMessage(`{"refId":"A0","datasource":{"type":"loki","uid":"nil"},"hide":false,"expr":"sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))","queryType":"instant","editorMode":"code"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"B","hide":false,"type":"math","datasource":{"uid":"__expr__","type":"__expr__"},"expression":"${A0}"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"C","hide":false,"type":"threshold","datasource":{"uid":"__expr__","type":"__expr__"},"conditions":[{"type":"query","evaluator":{"params":[0],"type":"gt"},"operator":{"type":"and"},"query":{"params":["C"]},"reducer":{"params":[],"type":"last"}}],"expression":"B"}`),
					},
				},
			},
			wantQueryText:            `sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))`,
			wantDuration:             model.Duration(5 * time.Minute),
			wantNotificationSettings: nil,
		},
		{
			name:    "update rule when contact_point is added even if queries are unchanged",
			queries: []string{`{job=".+"} | json | test="true"`},
			titles:  "Added Contact Point Rule",
			convConfig: model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:   "nil",
						RuleGroup:    "Every 5 Minutes",
						TimeWindow:   "5m",
						ContactPoint: new("security-slack"),
					},
				},
			},
			rule: &model.ProvisionedAlertRule{
				UID:                  "5c1c217a",
				Title:                "Old Alert Rule",
				NotificationSettings: nil,
				Data: []model.AlertQuery{
					{
						Model: json.RawMessage(`{"refId":"A0","datasource":{"type":"loki","uid":"nil"},"hide":false,"expr":"sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))","queryType":"instant","editorMode":"code"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"B","hide":false,"type":"math","datasource":{"uid":"__expr__","type":"__expr__"},"expression":"${A0}"}`),
					},
					{
						Model: json.RawMessage(`{"refId":"C","hide":false,"type":"threshold","datasource":{"uid":"__expr__","type":"__expr__"},"conditions":[{"type":"query","evaluator":{"params":[0],"type":"gt"},"operator":{"type":"and"},"query":{"params":["C"]},"reducer":{"params":[],"type":"last"}}],"expression":"B"}`),
					},
				},
			},
			wantQueryText:            `sum(count_over_time({job=\".+\"} | json | test=\"true\"[$__auto]))`,
			wantDuration:             model.Duration(5 * time.Minute),
			wantNotificationSettings: &model.AlertRuleNotificationSettings{Receiver: "security-slack"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i := NewIntegrator()
			i.config.Defaults.Integration = tt.integratorConfig
			err := i.ConvertToAlert(tt.rule, tt.queries, tt.titles, tt.convConfig, "test_conversion_file.json", "test_integrate_file.json", tt.convObject)
			if tt.wantError {
				assert.NotNil(t, err)
			} else {
				assert.NoError(t, err)
				if tt.wantUnchanged {
					// The rule should not be changed as the generated alert rule was identical
					assert.NotEqual(t, tt.titles, tt.rule.Title)
					if tt.wantNotificationSettings != nil {
						assert.Equal(t, tt.wantNotificationSettings, tt.rule.NotificationSettings)
					}
				} else {
					assert.Contains(t, string(tt.rule.Data[0].Model), tt.wantQueryText)
					assert.Equal(t, tt.wantDuration, tt.rule.Data[0].RelativeTimeRange.From)
					assert.Equal(t, tt.convConfig.Integration.RuleGroup, tt.rule.RuleGroup)
					assert.Equal(t, tt.convConfig.Integration.DataSource, tt.rule.Data[0].DatasourceUID)
					assert.Equal(t, tt.titles, tt.rule.Title)

					if tt.wantCombinerExpression != "" {
						combinerModel := string(tt.rule.Data[2].Model)
						assert.Contains(t, combinerModel, tt.wantCombinerExpression)
					}

					if tt.convConfig.Integration.Lookback != "" {
						lookbackDuration, err := time.ParseDuration(tt.convConfig.Integration.Lookback)
						assert.NoError(t, err)
						expectedTo := model.Duration(lookbackDuration)
						assert.Equal(t, tt.wantDuration, tt.rule.Data[0].RelativeTimeRange.From, "From should match expected duration (time window + lookback)")
						assert.Equal(t, expectedTo, tt.rule.Data[0].RelativeTimeRange.To, "To should be lookback duration")
					} else {
						assert.Equal(t, model.Duration(0), tt.rule.Data[0].RelativeTimeRange.To, "To should be 0 when no lookback")
					}
					if tt.wantLabels != nil {
						assert.Equal(t, tt.wantLabels, tt.rule.Labels)
					}
					if tt.wantAnnotations != nil {
						assert.Equal(t, tt.wantAnnotations, tt.rule.Annotations)
					}
					assert.Equal(t, tt.wantNotificationSettings, tt.rule.NotificationSettings)
				}
			}
		})
	}
}

func TestTemplateFuncs(t *testing.T) {
	withAllRules := templateFuncs(true)
	withoutAllRules := templateFuncs(false)

	assert.Contains(t, withAllRules, "highestLevel")
	assert.NotContains(t, withoutAllRules, "highestLevel")

	// Helpers that operate on a single rule stay available either way
	for _, name := range []string{"toUpper", "toLower", "replaceAll"} {
		assert.Contains(t, withAllRules, name)
		assert.Contains(t, withoutAllRules, name)
	}

	// The shared map must not be mutated by building a func map
	assert.NotContains(t, FuncMap, "highestLevel")
}

func TestHighestLevel(t *testing.T) {
	tests := []struct {
		name  string
		rules []model.SigmaRule
		want  string
	}{
		{name: "no rules", want: ""},
		{name: "informational", rules: []model.SigmaRule{{Level: "informational"}}, want: "informational"},
		{name: "highest regardless of order", rules: []model.SigmaRule{{Level: "high"}, {Level: "low"}, {Level: "medium"}}, want: "high"},
		{name: "normalizes level", rules: []model.SigmaRule{{Level: " HIGH "}, {Level: "medium"}}, want: "high"},
		{name: "ignores unknown levels", rules: []model.SigmaRule{{Level: "unknown"}, {Level: "medium"}}, want: "medium"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, highestLevel(tt.rules))
		})
	}
}

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name       string
		configPath string
		token      string
		changed    string
		deleted    string
		testFiles  string
		allRules   bool
		expConfig  model.Configuration
		expAdd     []string
		expDel     []string
		expTest    []string
		wantError  bool
	}{
		{
			name:       "valid loki config, single added file",
			configPath: "testdata/config.yml",
			token:      "my-test-token",
			changed:    "testdata/conv.json",
			deleted:    "",
			testFiles:  "testdata/conv.json testdata/conv2.json",
			allRules:   false,
			expConfig: model.Configuration{
				Version: 2,
				Folders: model.FoldersConfig{
					ConversionPath: "./testdata",
					DeploymentPath: "./testdata",
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{
						Target:      "loki",
						Format:      "default",
						Unsupported: new("skip"),
						FilePattern: "*.yml",
					},
					Integration: model.IntegrationConfig{
						DataSource:                   "grafanacloud-logs",
						FolderID:                     "XXXX",
						OrgID:                        1,
						TestQueries:                  new(true),
						From:                         "now-1h",
						To:                           "now",
						ContinueOnQueryTestingErrors: new(true),
					},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "conv",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
						},
					},
				},
			},
			expAdd:    []string{"testdata/conv.json"},
			expDel:    []string{},
			expTest:   []string{"testdata/conv.json", "testdata/conv2.json"},
			wantError: false,
		},
		{
			name:       "valid loki config, single added file, no test queries",
			configPath: "testdata/no-test-config.yml",
			token:      "my-test-token",
			changed:    "testdata/conv.json",
			deleted:    "",
			testFiles:  "testdata/conv.json testdata/conv2.json",
			allRules:   false,
			expConfig: model.Configuration{
				Version: 2,
				Folders: model.FoldersConfig{
					ConversionPath: "./testdata",
					DeploymentPath: "./testdata",
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{
						Target:      "loki",
						Format:      "default",
						Unsupported: new("skip"),
						FilePattern: "*.yml",
					},
					Integration: model.IntegrationConfig{
						DataSource:                   "grafanacloud-logs",
						FolderID:                     "XXXX",
						OrgID:                        1,
						TestQueries:                  new(false),
						From:                         "now-1h",
						To:                           "now",
						ContinueOnQueryTestingErrors: new(true),
					},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "conv",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
						},
					},
				},
			},
			expAdd:    []string{"testdata/conv.json"},
			expDel:    []string{},
			expTest:   []string{},
			wantError: false,
		},
		{
			name:       "valid es config, multiple files added, changed and removed",
			configPath: "testdata/es-config.yml",
			token:      "my-test-token",
			changed:    "testdata/conv1.json testdata/conv3.json",
			deleted:    "testdata/conv2.json testdata/conv4.json",
			testFiles:  "testdata/conv1.json testdata/conv3.json",
			allRules:   false,
			expConfig: model.Configuration{
				Version: 2,
				Folders: model.FoldersConfig{
					ConversionPath: "./testdata",
					DeploymentPath: "./testdata",
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{
						Target:      "esql",
						Format:      "default",
						Unsupported: new("skip"),
						FilePattern: "*.yml",
					},
					Integration: model.IntegrationConfig{
						DataSource:                   "grafanacloud-es-logs",
						DataSourceType:               "elasticsearch",
						FolderID:                     "XXXX",
						OrgID:                        1,
						TestQueries:                  new(true),
						From:                         "now-1h",
						To:                           "now",
						ContinueOnQueryTestingErrors: new(true),
					},
				},
				Configurations: []model.NamedConfigBlock{
					{Name: "conv1", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{RuleGroup: "Every 5 Minutes", TimeWindow: "5m"}}},
					{Name: "conv2", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{RuleGroup: "Every 10 Minutes", TimeWindow: "10m"}}},
					{Name: "conv3", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{RuleGroup: "Every 30 Minutes", TimeWindow: "30m"}}},
					{Name: "conv4", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{RuleGroup: "Every 20 Minutes", TimeWindow: "20m"}}},
				},
			},
			expAdd:    []string{"testdata/conv1.json", "testdata/conv3.json"},
			expDel:    []string{"testdata/conv2.json", "testdata/conv4.json"},
			expTest:   []string{"testdata/conv1.json", "testdata/conv3.json"},
			wantError: false,
		},
		{
			name:       "valid es config, multiple files added, changed and removed, subset of test files",
			configPath: "testdata/es-config.yml",
			token:      "my-test-token",
			changed:    "testdata/conv1.json testdata/conv3.json",
			deleted:    "testdata/conv2.json testdata/conv4.json",
			testFiles:  "testdata/conv1.json",
			allRules:   false,
			expConfig: model.Configuration{
				Version: 2,
				Folders: model.FoldersConfig{
					ConversionPath: "./testdata",
					DeploymentPath: "./testdata",
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{
						Target:      "esql",
						Format:      "default",
						Unsupported: new("skip"),
						FilePattern: "*.yml",
					},
					Integration: model.IntegrationConfig{
						DataSource:                   "grafanacloud-es-logs",
						DataSourceType:               "elasticsearch",
						FolderID:                     "XXXX",
						OrgID:                        1,
						TestQueries:                  new(true),
						From:                         "now-1h",
						To:                           "now",
						ContinueOnQueryTestingErrors: new(true),
					},
				},
				Configurations: []model.NamedConfigBlock{
					{Name: "conv1", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{RuleGroup: "Every 5 Minutes", TimeWindow: "5m"}}},
					{Name: "conv2", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{RuleGroup: "Every 10 Minutes", TimeWindow: "10m"}}},
					{Name: "conv3", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{RuleGroup: "Every 30 Minutes", TimeWindow: "30m"}}},
					{Name: "conv4", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{RuleGroup: "Every 20 Minutes", TimeWindow: "20m"}}},
				},
			},
			expAdd:    []string{"testdata/conv1.json", "testdata/conv3.json"},
			expDel:    []string{"testdata/conv2.json", "testdata/conv4.json"},
			expTest:   []string{"testdata/conv1.json"},
			wantError: false,
		},
		{
			name:       "load all files when ALL_RULES is true",
			configPath: "testdata/config.yml",
			token:      "my-test-token",
			changed:    "",
			deleted:    "",
			testFiles:  "",
			allRules:   true,
			expConfig: model.Configuration{
				Version: 2,
				Folders: model.FoldersConfig{
					ConversionPath: "./testdata",
					DeploymentPath: "./testdata",
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{
						Target:      "loki",
						Format:      "default",
						Unsupported: new("skip"),
						FilePattern: "*.yml",
					},
					Integration: model.IntegrationConfig{
						DataSource:                   "grafanacloud-logs",
						FolderID:                     "XXXX",
						OrgID:                        1,
						TestQueries:                  new(true),
						From:                         "now-1h",
						To:                           "now",
						ContinueOnQueryTestingErrors: new(true),
					},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "conv",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
						},
					},
				},
			},
			expAdd:    []string{"testdata/config.yml", "testdata/es-config.yml", "testdata/no-test-config.yml", "testdata/non-local-conv-config.yml", "testdata/non-local-deploy-config.yml", "testdata/per-config-test-queries.yml", "testdata/sample_rule.json", "testdata/tested_rule.json", "testdata/untested_rule.json"},
			expDel:    []string{},
			expTest:   []string{"testdata/config.yml", "testdata/es-config.yml", "testdata/no-test-config.yml", "testdata/non-local-conv-config.yml", "testdata/non-local-deploy-config.yml", "testdata/per-config-test-queries.yml", "testdata/sample_rule.json", "testdata/tested_rule.json", "testdata/untested_rule.json"},
			wantError: false,
		},
		{
			name:       "load all files when ALL_RULES is true, no test queries",
			configPath: "testdata/no-test-config.yml",
			token:      "my-test-token",
			changed:    "",
			deleted:    "",
			testFiles:  "",
			allRules:   true,
			expConfig: model.Configuration{
				Version: 2,
				Folders: model.FoldersConfig{
					ConversionPath: "./testdata",
					DeploymentPath: "./testdata",
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{
						Target:      "loki",
						Format:      "default",
						Unsupported: new("skip"),
						FilePattern: "*.yml",
					},
					Integration: model.IntegrationConfig{
						DataSource:                   "grafanacloud-logs",
						FolderID:                     "XXXX",
						OrgID:                        1,
						TestQueries:                  new(false),
						From:                         "now-1h",
						To:                           "now",
						ContinueOnQueryTestingErrors: new(true),
					},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "conv",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
						},
					},
				},
			},
			expAdd:    []string{"testdata/config.yml", "testdata/es-config.yml", "testdata/no-test-config.yml", "testdata/non-local-conv-config.yml", "testdata/non-local-deploy-config.yml", "testdata/per-config-test-queries.yml", "testdata/sample_rule.json", "testdata/tested_rule.json", "testdata/untested_rule.json"},
			expDel:    []string{},
			expTest:   []string{},
			wantError: false,
		},
		{
			name:       "load all files when ALL_RULES is true, per-config TestQueries respected",
			configPath: "testdata/per-config-test-queries.yml",
			token:      "my-test-token",
			changed:    "",
			deleted:    "",
			testFiles:  "",
			allRules:   true,
			expConfig: model.Configuration{
				Version: 2,
				Folders: model.FoldersConfig{
					ConversionPath: "./testdata",
					DeploymentPath: "./testdata",
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{
						Target:      "loki",
						Format:      "default",
						Unsupported: new("skip"),
						FilePattern: "*.yml",
					},
					Integration: model.IntegrationConfig{
						DataSource:                   "grafanacloud-logs",
						FolderID:                     "XXXX",
						OrgID:                        1,
						TestQueries:                  new(false),
						From:                         "now-1h",
						To:                           "now",
						ContinueOnQueryTestingErrors: new(true),
					},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "tested",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Every 5 Minutes", TimeWindow: "5m", TestQueries: new(true)},
						},
					},
					{
						Name: "untested",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Every 5 Minutes", TimeWindow: "5m"},
						},
					},
				},
			},
			expAdd:    []string{"testdata/config.yml", "testdata/es-config.yml", "testdata/no-test-config.yml", "testdata/non-local-conv-config.yml", "testdata/non-local-deploy-config.yml", "testdata/per-config-test-queries.yml", "testdata/sample_rule.json", "testdata/tested_rule.json", "testdata/untested_rule.json"},
			expDel:    []string{},
			expTest:   []string{"testdata/tested_rule.json"},
			wantError: false,
		},

		{
			name:       "missing config file",
			configPath: "testdata/missing_config.yml",
			testFiles:  "",
			allRules:   false,
			wantError:  true,
		},
		{
			name:       "no path",
			configPath: "",
			testFiles:  "",
			allRules:   false,
			wantError:  true,
		},
		{
			name:       "non-local config file",
			configPath: "../testdata/missing_config.yml",
			testFiles:  "",
			allRules:   false,
			wantError:  true,
		},
		{
			name:       "conversion path is not local",
			configPath: "testdata/non-local-conv-config.yml",
			testFiles:  "",
			allRules:   false,
			wantError:  true,
		},
		{
			name:       "deployment path is not local",
			configPath: "testdata/non-local-deploy-config.yml",
			testFiles:  "",
			allRules:   false,
			wantError:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Setenv("INTEGRATOR_CONFIG_PATH", tt.configPath)
			os.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", tt.token)
			os.Setenv("CHANGED_FILES", tt.changed)
			os.Setenv("DELETED_FILES", tt.deleted)
			os.Setenv("TEST_FILES", tt.testFiles)
			if tt.allRules {
				os.Setenv("ALL_RULES", "true")
			} else {
				os.Setenv("ALL_RULES", "false")
			}

			i := NewIntegrator()
			err := i.LoadConfig()
			if tt.wantError {
				assert.NotNil(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expConfig, i.config)
				assert.Equal(t, tt.expAdd, i.addedFiles)
				assert.Equal(t, tt.expDel, i.removedFiles)
				assert.Equal(t, tt.expTest, i.testFiles)
			}
		})
	}
	defer os.Unsetenv("INTEGRATOR_CONFIG_PATH")
	defer os.Unsetenv("INTEGRATOR_GRAFANA_SA_TOKEN")
	defer os.Unsetenv("CHANGED_FILES")
	defer os.Unsetenv("DELETED_FILES")
	defer os.Unsetenv("TEST_FILES")
	defer os.Unsetenv("ALL_RULES")
}

func TestLoadConfigIgnoresEmptyTestFilesWithDotConversionPath(t *testing.T) {
	configFile, err := os.CreateTemp(".", "test_dot_conversion_path_*.yml")
	require.NoError(t, err)
	t.Cleanup(func() { os.Remove(configFile.Name()) })
	deployDir, err := os.MkdirTemp(".", "test-dot-conversion-path-*")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(deployDir) })

	_, err = configFile.WriteString("version: 2\nfolders:\n  conversion_path: \".\"\n  deployment_path: \"" + deployDir + "\"\n" +
		"defaults:\n  integration:\n    data_source: ds\n    folder_id: XXXX\n    org_id: 1\n    test_queries: true\n")
	require.NoError(t, err)
	require.NoError(t, configFile.Close())

	t.Setenv("INTEGRATOR_CONFIG_PATH", configFile.Name())
	t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-test-token")
	t.Setenv("CHANGED_FILES", "")
	t.Setenv("DELETED_FILES", "")
	t.Setenv("MANUAL_FILES", "")
	t.Setenv("ALL_RULES", "false")
	// An unset TEST_FILES splits into a single empty entry, which must not be treated as a file
	t.Setenv("TEST_FILES", "")

	i := NewIntegrator()
	require.NoError(t, i.LoadConfig())
	assert.Empty(t, i.testFiles)
	assert.Empty(t, i.addedFiles)
}

func TestTestQueriesEnabledForFile(t *testing.T) {
	makeConfig := func(defaultsEnabled bool, cfgs ...model.NamedConfigBlock) model.Configuration {
		return model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: &defaultsEnabled},
			},
			Configurations: cfgs,
		}
	}
	namedCfg := func(name string, enabled bool) model.NamedConfigBlock {
		return model.NamedConfigBlock{
			Name: name,
			ConfigBlock: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: &enabled},
			},
		}
	}
	// A configuration that does not set test_queries, so it inherits the default
	unsetCfg := func(name string) model.NamedConfigBlock {
		return model.NamedConfigBlock{Name: name}
	}

	tests := []struct {
		name     string
		filename string
		config   model.Configuration
		want     bool
	}{
		{
			name:     "defaults true, no named config match",
			filename: "unrelated.json",
			config:   makeConfig(true, namedCfg("myconv", false)),
			want:     true,
		},
		{
			name:     "defaults false, no named config match",
			filename: "unrelated.json",
			config:   makeConfig(false, namedCfg("myconv", true)),
			want:     false,
		},
		{
			name:     "defaults false, matching config has TestQueries true",
			filename: "myconv_rule.json",
			config:   makeConfig(false, namedCfg("myconv", true)),
			want:     true,
		},
		{
			name:     "defaults false, matching config has TestQueries false",
			filename: "myconv_rule.json",
			config:   makeConfig(false, namedCfg("myconv", false)),
			want:     false,
		},
		{
			name:     "defaults true, matching config explicitly sets TestQueries false",
			filename: "myconv_rule.json",
			config:   makeConfig(true, namedCfg("myconv", false)),
			want:     false,
		},
		{
			name:     "defaults true, matching config does not set TestQueries",
			filename: "myconv_rule.json",
			config:   makeConfig(true, unsetCfg("myconv")),
			want:     true,
		},
		{
			name:     "defaults false, matching config does not set TestQueries",
			filename: "myconv_rule.json",
			config:   makeConfig(false, unsetCfg("myconv")),
			want:     false,
		},
		{
			name:     "prefix match is exact (underscore separator required)",
			filename: "myconvmore_rule.json",
			config:   makeConfig(false, namedCfg("myconv", true)),
			want:     false,
		},
		{
			name:     "longest matching name wins when one name prefixes another (shorter listed first)",
			filename: "web_proxy_rule.json",
			config:   makeConfig(false, namedCfg("web", false), namedCfg("web_proxy", true)),
			want:     true,
		},
		{
			name:     "longest matching name wins when one name prefixes another (longer listed first)",
			filename: "web_proxy_rule.json",
			config:   makeConfig(false, namedCfg("web_proxy", false), namedCfg("web", true)),
			want:     false,
		},
		{
			name:     "shorter name still matches its own files",
			filename: "web_rule.json",
			config:   makeConfig(false, namedCfg("web", true), namedCfg("web_proxy", false)),
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := testQueriesEnabledForFile(tt.filename, tt.config)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDoConversions(t *testing.T) {
	tests := []struct {
		name           string
		addedFiles     []string
		convOutput     model.ConversionOutput
		wantError      bool
		wantFileExists bool
	}{
		{
			name:       "single conversion success",
			addedFiles: []string{"test_conv.json"},
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv",
				Queries:        []string{"{job=`test`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			wantError:      false,
			wantFileExists: true,
		},
		{
			name:       "no queries conversion",
			addedFiles: []string{"test_conv_no_queries.json"},
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv",
				Queries:        []string{},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			wantError:      false,
			wantFileExists: false,
		},
		{
			name:       "no matching config",
			addedFiles: []string{"test_unknown.json"},
			convOutput: model.ConversionOutput{
				ConversionName: "unknown_conversion",
				Queries:        []string{"{job=`test`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			wantError:      false,
			wantFileExists: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create temporary test directory
			testDir := filepath.Join("testdata", "test_do_conversions", tt.name)
			err := os.MkdirAll(testDir, 0o755)
			assert.NoError(t, err)
			defer os.RemoveAll(testDir)

			// Create conversion and deployment subdirectories
			convPath := filepath.Join(testDir, "conv")
			deployPath := filepath.Join(testDir, "deploy")
			err = os.MkdirAll(convPath, 0o755)
			assert.NoError(t, err)
			err = os.MkdirAll(deployPath, 0o755)
			assert.NoError(t, err)

			// Create test configuration
			config := model.Configuration{
				Folders: model.FoldersConfig{
					ConversionPath: convPath,
					DeploymentPath: deployPath,
				},
				Defaults: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "test-datasource", FolderID: "test-folder", OrgID: 1},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "test_conv",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Test Rules", TimeWindow: "5m"},
						},
					},
				},
			}

			// Create conversion output files
			convFiles := make([]string, len(tt.addedFiles))
			for i, fileName := range tt.addedFiles {
				convBytes, err := json.Marshal(tt.convOutput)
				assert.NoError(t, err)
				convFile := filepath.Join(convPath, fileName)
				err = os.WriteFile(convFile, convBytes, 0o600)
				assert.NoError(t, err)
				convFiles[i] = convFile
			}

			// Set up integrator
			i := &Integrator{
				config:     config,
				addedFiles: convFiles,
			}

			// Run DoConversions
			err = i.DoConversions()
			if tt.wantError {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)

			// Verify alert rule file creation
			if tt.wantFileExists {
				convID, _, err := summariseSigmaRules(tt.convOutput.Rules)
				assert.NoError(t, err)
				ruleUID := getRuleUID(tt.convOutput.ConversionName, convID)

				// Check for deployment files
				files, err := os.ReadDir(deployPath)
				assert.NoError(t, err)

				// Should have at least one file if wantFileExists is true
				assert.Greater(t, len(files), 0)

				// Check that the expected file pattern exists
				expectedPattern := fmt.Sprintf("alert_rule_%s_", tt.convOutput.ConversionName)
				found := false
				for _, file := range files {
					if strings.Contains(file.Name(), expectedPattern) && strings.Contains(file.Name(), ruleUID) {
						found = true
						break
					}
				}
				assert.True(t, found, "Expected alert rule file not found")
			} else {
				// Verify no files were created
				files, err := os.ReadDir(deployPath)
				assert.NoError(t, err)
				assert.Equal(t, 0, len(files))
			}
		})
	}
}

func TestDoConversionsMultipleConfigurations(t *testing.T) {
	// Two conversions with entirely different datasources, folder IDs, org IDs, and rule groups.
	// Verifies that per-configuration integration settings are applied independently.
	testDir := filepath.Join("testdata", "test_do_conversions_multi")
	err := os.MkdirAll(testDir, 0o755)
	assert.NoError(t, err)
	defer os.RemoveAll(testDir)

	convPath := filepath.Join(testDir, "conv")
	deployPath := filepath.Join(testDir, "deploy")
	assert.NoError(t, os.MkdirAll(convPath, 0o755))
	assert.NoError(t, os.MkdirAll(deployPath, 0o755))

	config := model.Configuration{
		Folders: model.FoldersConfig{
			ConversionPath: convPath,
			DeploymentPath: deployPath,
		},
		Defaults: model.ConfigBlock{
			// Defaults intentionally differ from per-config values to confirm overrides are applied
			Conversion:  model.ConversionConfig{Target: "loki"},
			Integration: model.IntegrationConfig{DataSource: "default-ds", FolderID: "default-folder", OrgID: 99},
		},
		Configurations: []model.NamedConfigBlock{
			{
				Name: "conv_loki",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:          "loki-logs-ds",
						FolderID:            "folder-loki",
						OrgID:               10,
						RuleGroup:           "Loki Alerts",
						TimeWindow:          "5m",
						Lookback:            "2m",
						QueryModel:          `{"refId":"%s","datasource":{"type":"custom-model","uid":"%s"},"expr":"%s"}`,
						TemplateLabels:      map[string]string{"team": "loki-team"},
						TemplateAnnotations: map[string]string{"summary": "loki alert"},
					},
				},
			},
			{
				Name: "conv_es",
				ConfigBlock: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "esql"},
					Integration: model.IntegrationConfig{
						DataSource:          "es-logs-ds",
						DataSourceType:      "elasticsearch",
						FolderID:            "folder-es",
						OrgID:               20,
						RuleGroup:           "ES Alerts",
						TimeWindow:          "10m",
						Lookback:            "5m",
						TemplateLabels:      map[string]string{"team": "es-team"},
						TemplateAnnotations: map[string]string{"summary": "es alert"},
					},
				},
			},
		},
	}

	lokiConv := model.ConversionOutput{
		ConversionName: "conv_loki",
		Queries:        []string{`{job="loki-test"} | json`},
		Rules:          []model.SigmaRule{{ID: "11111111-1111-4111-8111-111111111111", Title: "Loki Rule"}},
	}
	esConv := model.ConversionOutput{
		ConversionName: "conv_es",
		Queries:        []string{`from * | where service == "test"`},
		Rules:          []model.SigmaRule{{ID: "22222222-2222-4222-8222-222222222222", Title: "ES Rule"}},
	}

	lokiConvFile := filepath.Join(convPath, "conv_loki_rule.json")
	esConvFile := filepath.Join(convPath, "conv_es_rule.json")

	lokiBytes, err := json.Marshal(lokiConv)
	assert.NoError(t, err)
	esBytes, err := json.Marshal(esConv)
	assert.NoError(t, err)

	assert.NoError(t, os.WriteFile(lokiConvFile, lokiBytes, 0o600))
	assert.NoError(t, os.WriteFile(esConvFile, esBytes, 0o600))

	i := &Integrator{
		config:     config,
		addedFiles: []string{lokiConvFile, esConvFile},
	}

	assert.NoError(t, i.DoConversions())

	// Read output alert rule files
	files, err := os.ReadDir(deployPath)
	assert.NoError(t, err)
	assert.Len(t, files, 2, "expected one alert file per conversion")

	var lokiRule, esRule model.ProvisionedAlertRule
	for _, f := range files {
		content, err := os.ReadFile(filepath.Join(deployPath, f.Name()))
		assert.NoError(t, err)
		var rule model.ProvisionedAlertRule
		assert.NoError(t, json.Unmarshal(content, &rule))
		switch {
		case strings.HasPrefix(f.Name(), "alert_rule_conv_loki_"):
			lokiRule = rule
		case strings.HasPrefix(f.Name(), "alert_rule_conv_es_"):
			esRule = rule
		default:
			t.Errorf("unexpected deployment file: %s", f.Name())
		}
	}

	// Loki conversion assertions
	assert.Equal(t, int64(10), lokiRule.OrgID, "loki orgID")
	assert.Equal(t, "folder-loki", lokiRule.FolderUID, "loki folderID")
	assert.Equal(t, "Loki Alerts", lokiRule.RuleGroup, "loki ruleGroup")
	assert.Equal(t, "loki-logs-ds", lokiRule.Data[0].DatasourceUID, "loki datasource UID")
	assert.Contains(t, string(lokiRule.Data[0].Model), `"type":"custom-model"`, "loki uses custom query_model")
	assert.Equal(t, "2m", lokiRule.Annotations["Lookback"], "loki lookback")
	assert.Equal(t, "loki-team", lokiRule.Labels["team"], "loki template label")
	assert.Equal(t, "loki alert", lokiRule.Annotations["summary"], "loki template annotation")

	// Elasticsearch conversion assertions
	assert.Equal(t, int64(20), esRule.OrgID, "es orgID")
	assert.Equal(t, "folder-es", esRule.FolderUID, "es folderID")
	assert.Equal(t, "ES Alerts", esRule.RuleGroup, "es ruleGroup")
	assert.Equal(t, "es-logs-ds", esRule.Data[0].DatasourceUID, "es datasource UID")
	assert.Contains(t, string(esRule.Data[0].Model), `"type":"elasticsearch"`, "es query model type")
	assert.Contains(t, string(esRule.Data[0].Model), `"uid":"es-logs-ds"`, "es query model uid")
	assert.Equal(t, "5m", esRule.Annotations["Lookback"], "es lookback")
	assert.Equal(t, "es-team", esRule.Labels["team"], "es template label")
	assert.Equal(t, "es alert", esRule.Annotations["summary"], "es template annotation")

	// Cross-check: values must not bleed between the two conversions
	assert.NotEqual(t, lokiRule.OrgID, esRule.OrgID)
	assert.NotEqual(t, lokiRule.FolderUID, esRule.FolderUID)
	assert.NotEqual(t, lokiRule.RuleGroup, esRule.RuleGroup)
	assert.NotEqual(t, lokiRule.Data[0].DatasourceUID, esRule.Data[0].DatasourceUID)
	assert.NotEqual(t, lokiRule.Annotations["Lookback"], esRule.Annotations["Lookback"])
	assert.NotEqual(t, lokiRule.Labels["team"], esRule.Labels["team"])
	assert.NotEqual(t, lokiRule.Annotations["summary"], esRule.Annotations["summary"])
}

func TestDoCleanup(t *testing.T) {
	tests := []struct {
		name                     string
		removedFiles             []string
		createOrphanedConversion bool
		createOrphanedDeployment bool
		wantError                bool
	}{
		{
			name:         "cleanup removed files",
			removedFiles: []string{"test_conv.json"},
			wantError:    false,
		},
		{
			name:                     "cleanup orphaned conversion files",
			removedFiles:             []string{},
			createOrphanedConversion: true,
			wantError:                false,
		},
		{
			name:                     "cleanup orphaned deployment files",
			removedFiles:             []string{},
			createOrphanedDeployment: true,
			wantError:                false,
		},
		{
			name:         "no files to cleanup",
			removedFiles: []string{},
			wantError:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create temporary test directory
			testDir := filepath.Join("testdata", "test_do_cleanup", tt.name)
			err := os.MkdirAll(testDir, 0o755)
			assert.NoError(t, err)
			defer os.RemoveAll(testDir)

			// Create conversion and deployment subdirectories
			convPath := filepath.Join(testDir, "conv")
			deployPath := filepath.Join(testDir, "deploy")
			err = os.MkdirAll(convPath, 0o755)
			assert.NoError(t, err)
			err = os.MkdirAll(deployPath, 0o755)
			assert.NoError(t, err)

			// Create test configuration
			config := model.Configuration{
				Folders: model.FoldersConfig{
					ConversionPath: convPath,
					DeploymentPath: deployPath,
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "test_conv",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Test Rules", TimeWindow: "5m"},
						},
					},
				},
			}

			// Create files to be removed
			removedFilePaths := make([]string, len(tt.removedFiles))
			for i, fileName := range tt.removedFiles {
				// Create dummy deployment file that should be removed
				deployFile := filepath.Join(deployPath, fmt.Sprintf("alert_rule_%s_test_123abc.json", strings.TrimSuffix(fileName, ".json")))
				dummyRule := &model.ProvisionedAlertRule{
					UID:       "123abc",
					Title:     "Test Rule",
					RuleGroup: "Test Rules",
				}
				err = writeRuleToFile(dummyRule, deployFile, false)
				assert.NoError(t, err)
				removedFilePaths[i] = filepath.Join(convPath, fileName)
			}

			// Create orphaned conversion file
			if tt.createOrphanedConversion {
				orphanedConv := model.ConversionOutput{
					ConversionName: "orphaned_conversion",
					Queries:        []string{"{job=`test`} | json"},
					Rules: []model.SigmaRule{
						{
							ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
							Title: "Orphaned Rule",
						},
					},
				}
				convBytes, err := json.Marshal(orphanedConv)
				assert.NoError(t, err)
				orphanedFile := filepath.Join(convPath, "orphaned.json")
				err = os.WriteFile(orphanedFile, convBytes, 0o600)
				assert.NoError(t, err)
			}

			// Create orphaned deployment file
			if tt.createOrphanedDeployment {
				orphanedDeployFile := filepath.Join(deployPath, "alert_rule_orphaned_deploy_456def.json")
				dummyRule := &model.ProvisionedAlertRule{
					UID:       "456def",
					Title:     "Orphaned Deploy Rule",
					RuleGroup: "Test Rules",
					Annotations: map[string]string{
						"ConversionFile": "/path/to/nonexistent/conversion.json",
					},
				}
				err = writeRuleToFile(dummyRule, orphanedDeployFile, false)
				assert.NoError(t, err)
			}

			// Set up integrator
			i := &Integrator{
				config:       config,
				removedFiles: removedFilePaths,
			}

			// Run DoCleanup
			err = i.DoCleanup()
			if tt.wantError {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)

			// Verify files were cleaned up appropriately
			if len(tt.removedFiles) > 0 {
				files, err := os.ReadDir(deployPath)
				assert.NoError(t, err)
				// Should have fewer files after cleanup (or none if all were removed)
				for _, file := range files {
					for _, removedFile := range tt.removedFiles {
						baseRemoved := strings.TrimSuffix(removedFile, ".json")
						assert.NotContains(t, file.Name(), fmt.Sprintf("alert_rule_%s_", baseRemoved))
					}
				}
			}

			if tt.createOrphanedConversion {
				// Verify orphaned conversion file was removed
				_, err = os.Stat(filepath.Join(convPath, "orphaned.json"))
				assert.True(t, os.IsNotExist(err), "Orphaned conversion file should be deleted")
			}

			if tt.createOrphanedDeployment {
				// Verify orphaned deployment file was removed
				_, err = os.Stat(filepath.Join(deployPath, "alert_rule_orphaned_deploy_456def.json"))
				assert.True(t, os.IsNotExist(err), "Orphaned deployment file should be deleted")
			}
		})
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name                      string
		addedFiles                []string
		testFiles                 []string
		convOutput                model.ConversionOutput
		expectConversionFiles     int
		expectQueryTestingResults bool
	}{
		{
			name:       "conversion and testing same files",
			addedFiles: []string{"test_conv.json"},
			testFiles:  []string{"test_conv.json"},
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv",
				Queries:        []string{"{job=`test`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			expectConversionFiles:     1,
			expectQueryTestingResults: true,
		},
		{
			name:       "conversion and testing different files",
			addedFiles: []string{"test_conv1.json"},
			testFiles:  []string{"test_conv1.json", "test_conv2.json"},
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv",
				Queries:        []string{"{job=`test`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			expectConversionFiles:     1,
			expectQueryTestingResults: true,
		},
		{
			name:       "only conversion no testing",
			addedFiles: []string{"test_conv.json"},
			testFiles:  []string{},
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv",
				Queries:        []string{"{job=`test`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			expectConversionFiles:     1,
			expectQueryTestingResults: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create temporary test directory
			testDir := filepath.Join("testdata", "test_new_architecture", tt.name)
			err := os.MkdirAll(testDir, 0o755)
			assert.NoError(t, err)
			defer os.RemoveAll(testDir)

			// Create conversion and deployment subdirectories
			convPath := filepath.Join(testDir, "conv")
			deployPath := filepath.Join(testDir, "deploy")
			err = os.MkdirAll(convPath, 0o755)
			assert.NoError(t, err)
			err = os.MkdirAll(deployPath, 0o755)
			assert.NoError(t, err)

			// Create test configuration
			config := model.Configuration{
				Folders: model.FoldersConfig{
					ConversionPath: convPath,
					DeploymentPath: deployPath,
				},
				Defaults: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "test-datasource", FolderID: "test-folder", OrgID: 1, TestQueries: new(true), From: "now-1h", To: "now"},
					Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{"https://test.grafana.com"}, Timeout: "5s"},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "test_conv",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Test Rules", TimeWindow: "5m"},
						},
					},
				},
			}

			// Create conversion output files for both conversion and testing
			var addedFilePaths []string
			var testFilePaths []string

			allFiles := make(map[string]bool)
			for _, fileName := range tt.addedFiles {
				allFiles[fileName] = true
			}
			for _, fileName := range tt.testFiles {
				allFiles[fileName] = true
			}

			for fileName := range allFiles {
				convBytes, err := json.Marshal(tt.convOutput)
				assert.NoError(t, err)
				convFile := filepath.Join(convPath, fileName)
				err = os.WriteFile(convFile, convBytes, 0o600)
				assert.NoError(t, err)

				for _, addedFileName := range tt.addedFiles {
					if fileName == addedFileName {
						addedFilePaths = append(addedFilePaths, convFile)
					}
				}
				for _, testFileName := range tt.testFiles {
					if fileName == testFileName {
						testFilePaths = append(testFilePaths, convFile)
					}
				}
			}

			// Create a temporary output file for capturing outputs
			outputFile, err := os.CreateTemp("", "github-output")
			assert.NoError(t, err)
			defer os.Remove(outputFile.Name())

			// Setup environment for the test
			os.Setenv("GITHUB_OUTPUT", outputFile.Name())
			defer os.Unsetenv("GITHUB_OUTPUT")

			// Set up integrator
			i := &Integrator{
				config:       config,
				addedFiles:   addedFilePaths,
				testFiles:    testFilePaths,
				removedFiles: []string{},
			}

			// Create mock query executor
			mockDatasourceQuery := newTestDatasourceQuery()

			// Save original executor and restore after test
			originalDatasourceQuery := DefaultDatasourceQuery
			DefaultDatasourceQuery = mockDatasourceQuery
			defer func() {
				DefaultDatasourceQuery = originalDatasourceQuery
			}()

			// Set environment variable for API token
			os.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "test-api-token")
			defer os.Unsetenv("INTEGRATOR_GRAFANA_SA_TOKEN")

			// Call Run
			err = i.Run()
			assert.NoError(t, err)

			// Verify conversion files were created
			files, err := os.ReadDir(deployPath)
			assert.NoError(t, err)
			assert.Equal(t, tt.expectConversionFiles, len(files))

			// Verify rules_integrated output was set
			_, err = outputFile.Seek(0, 0)
			assert.NoError(t, err)
			outputBytes, err := io.ReadAll(outputFile)
			assert.NoError(t, err)
			outputContent := string(outputBytes)
			assert.Contains(t, outputContent, "rules_integrated=")
		})
	}
}

func TestReadWriteAlertRule(t *testing.T) {
	// A simple test of reading and writing alert rule files
	rule := &model.ProvisionedAlertRule{}
	err := readRuleFromFile(rule, "testdata/sample_rule.json")
	assert.NoError(t, err)
	err = writeRuleToFile(rule, "testdata/sample_rule.json", false)
	assert.NoError(t, err)
}

func TestSummariseSigmaRules(t *testing.T) {
	tests := []struct {
		name      string
		rules     []model.SigmaRule
		wantID    uuid.UUID
		wantTitle string
		wantError bool
	}{
		{
			name: "valid rule",
			rules: []model.SigmaRule{
				{ID: "996f8884-9144-40e7-ac63-29090ccde9a0", Title: "Rule 1"},
			},
			wantID:    uuid.MustParse("996f8884-9144-40e7-ac63-29090ccde9a0"),
			wantTitle: "Rule 1",
			wantError: false,
		},
		{
			name:      "no rules",
			rules:     []model.SigmaRule{},
			wantError: true,
		},
		{
			name: "multiple rules",
			rules: []model.SigmaRule{
				{ID: "a6b097fd-44d2-413f-b5cd-0916e22e6d5c", Title: "Rule 1"},
				{ID: "37f6f301-ddba-496f-9a84-853886ffff6b", Title: "Rule 2"},
			},
			wantID:    uuid.MustParse("914664fc-9968-4850-af49-8c2e64d19237"),
			wantTitle: "Rule 1 & Rule 2",
			wantError: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, title, err := summariseSigmaRules(tt.rules)
			if tt.wantError {
				assert.NotNil(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.wantID, id)
				assert.Equal(t, id.Version(), uuid.Version(0x4))
				assert.Equal(t, tt.wantTitle, title)
			}
		})
	}
}

// No query testing in this test
func TestIntegratorRun(t *testing.T) {
	tests := []struct {
		name                string
		conversionName      string
		convOutput          model.ConversionOutput
		wantQueries         []string
		wantTitles          string
		removedFiles        []string
		wantError           bool
		wantAnnotations     map[string]string
		wantOrphanedCleanup bool
	}{
		{
			name:           "single rule single query",
			conversionName: "test_conv1",
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv1",
				Queries:        []string{"{job=`test`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			wantQueries:  []string{"sum(count_over_time({job=`test`} | json[$__auto]))"},
			wantTitles:   "Test Rule",
			removedFiles: []string{},
			wantError:    false,
		},
		{
			name:           "multiple rules multiple queries",
			conversionName: "test_conv2",
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv2",
				Queries: []string{
					"{job=`test1`} | json",
					"{job=`test2`} | json",
				},
				Rules: []model.SigmaRule{
					{
						ID:    "a6b097fd-44d2-413f-b5cd-0916e22e6d5c",
						Title: "Test Rule 1",
					},
					{
						ID:    "37f6f301-ddba-496f-9a84-853886ffff6b",
						Title: "Test Rule 2",
					},
				},
			},
			wantQueries: []string{
				"sum(count_over_time({job=`test1`} | json[$__auto]))",
				"sum(count_over_time({job=`test2`} | json[$__auto]))",
			},
			wantTitles:   "Test Rule 1 & Test Rule 2",
			removedFiles: []string{},
			wantError:    false,
		},
		{
			name:           "no queries",
			conversionName: "test_conv4",
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv4",
				Queries:        []string{},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			wantQueries:  []string{},
			removedFiles: []string{},
			wantError:    false,
		},
		{
			name:           "remove existing alert rule",
			conversionName: "test_conv5",
			convOutput: model.ConversionOutput{
				ConversionName: "test_conv5",
				Queries:        []string{"{job=`test`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Rule",
					},
				},
			},
			wantQueries:  []string{"sum(count_over_time({job=`test`} | json[$__auto]))"},
			wantTitles:   "Test Rule",
			removedFiles: []string{"testdata/test_conv5.json"},
			wantError:    false,
		},
		{
			name:           "verify annotations are added",
			conversionName: "test_annotations",
			convOutput: model.ConversionOutput{
				ConversionName: "test_annotations",
				Queries:        []string{"{job=`test`} | json", "{service=`api`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Annotations Rule",
					},
				},
			},
			wantQueries:  []string{"sum(count_over_time({job=`test`} | json[$__auto]))", "sum(count_over_time({service=`api`} | json[$__auto]))"},
			wantTitles:   "Test Annotations Rule",
			removedFiles: []string{},
			wantError:    false,
			wantAnnotations: map[string]string{
				"Query":          "{job=`test`} | json",
				"TimeWindow":     "5m",
				"LogSourceUid":   "test-datasource",
				"LogSourceType":  "loki",
				"Lookback":       "2m",
				"ConversionFile": "test_annotations.json",
			},
		},
		{
			name:           "cleanup orphaned files",
			conversionName: "orphaned_test",
			convOutput: model.ConversionOutput{
				ConversionName: "orphaned_test",
				Queries:        []string{"{job=`orphaned`} | json"},
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Orphaned Test Rule",
					},
				},
			},
			wantQueries:         []string{},
			wantTitles:          "",
			removedFiles:        []string{},
			wantOrphanedCleanup: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create temporary test directory
			testDir := filepath.Join("testdata", "test_run", tt.name)
			err := os.MkdirAll(testDir, 0o755)
			assert.NoError(t, err)
			defer os.RemoveAll(testDir)

			// Set up the github output file
			oldGithubOutput := os.Getenv("GITHUB_OUTPUT")
			os.Setenv("GITHUB_OUTPUT", filepath.Join(testDir, "github-output"))
			defer os.Setenv("GITHUB_OUTPUT", oldGithubOutput)

			// Create conversion and deployment subdirectories
			convPath := filepath.Join(testDir, "conv")
			deployPath := filepath.Join(testDir, "deploy")
			err = os.MkdirAll(convPath, 0o755)
			assert.NoError(t, err)
			err = os.MkdirAll(deployPath, 0o755)
			assert.NoError(t, err)

			// Create test configuration
			configurations := []model.NamedConfigBlock{}

			// For orphaned cleanup test cases, don't include the conversion in config
			if !tt.wantOrphanedCleanup {
				configurations = []model.NamedConfigBlock{
					{
						Name: tt.conversionName,
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{RuleGroup: "Test Rules", TimeWindow: "5m", Lookback: "2m"},
						},
					},
				}
			}

			config := model.Configuration{
				Folders: model.FoldersConfig{
					ConversionPath: convPath,
					DeploymentPath: deployPath,
				},
				Defaults: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{DataSource: "test-datasource", FolderID: "test-folder", OrgID: 1},
				},
				Configurations: configurations,
			}

			// Create test conversion output file
			convBytes, err := json.Marshal(tt.convOutput)
			assert.NoError(t, err)
			convFile := filepath.Join(convPath, tt.conversionName+".json")
			err = os.WriteFile(convFile, convBytes, 0o600)
			assert.NoError(t, err)

			// For orphaned cleanup test, create a deployment file that references a missing conversion file
			if tt.wantOrphanedCleanup {
				convID, _, err := summariseSigmaRules(tt.convOutput.Rules)
				assert.NoError(t, err)
				ruleUID := getRuleUID(tt.conversionName, convID)
				deployFile := filepath.Join(deployPath, fmt.Sprintf("alert_rule_%s_%s.json", tt.conversionName, ruleUID))

				// Create a deployment file that references a non-existent conversion file
				dummyRule := &model.ProvisionedAlertRule{
					UID:       ruleUID,
					Title:     tt.wantTitles,
					RuleGroup: "Test Rules",
					Annotations: map[string]string{
						"ConversionFile": "/path/to/non/existent/conversion.json", // References missing file
					},
				}
				err = writeRuleToFile(dummyRule, deployFile, false)
				assert.NoError(t, err)
			}

			// For the remove test case, create a deployment file that should be removed
			if len(tt.removedFiles) > 0 {
				convID, _, err := summariseSigmaRules(tt.convOutput.Rules)
				assert.NoError(t, err)
				ruleUID := getRuleUID(tt.conversionName, convID)
				deployFile := filepath.Join(deployPath, fmt.Sprintf("alert_rule_%s_%s_%s.json", tt.conversionName, tt.conversionName, ruleUID))

				// Create a dummy alert rule file
				dummyRule := &model.ProvisionedAlertRule{
					UID:       ruleUID,
					Title:     tt.wantTitles,
					RuleGroup: "Test Rules",
				}
				err = writeRuleToFile(dummyRule, deployFile, false)
				assert.NoError(t, err)
			}

			// Set up integrator
			i := &Integrator{
				config:       config,
				addedFiles:   []string{convFile},
				removedFiles: tt.removedFiles,
				testFiles:    []string{}, // No query testing in this test
			}

			// Run integration
			err = i.Run()
			if tt.wantError {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)

			// For orphaned cleanup test cases, verify files were cleaned up
			if tt.wantOrphanedCleanup {
				// Check that conversion file was cleaned up
				convFile := filepath.Join(convPath, tt.conversionName+".json")
				_, err = os.Stat(convFile)
				assert.True(t, os.IsNotExist(err), "Expected orphaned conversion file to be deleted but it still exists")

				// Check that deployment file was also cleaned up
				convID, _, err := summariseSigmaRules(tt.convOutput.Rules)
				assert.NoError(t, err)
				ruleUID := getRuleUID(tt.conversionName, convID)
				deployFile := filepath.Join(deployPath, fmt.Sprintf("alert_rule_%s_%s.json", tt.conversionName, ruleUID))
				_, err = os.Stat(deployFile)
				assert.True(t, os.IsNotExist(err), "Expected orphaned deployment file to be deleted but it still exists")
				return
			}

			// For cases with no queries, just verify no files were created
			if len(tt.wantQueries) == 0 {
				files, err := os.ReadDir(deployPath)
				assert.NoError(t, err)
				assert.Equal(t, 0, len(files))
				return
			}

			// Verify output file
			convID, _, err := summariseSigmaRules(tt.convOutput.Rules)
			assert.NoError(t, err)

			ruleUID := getRuleUID(tt.conversionName, convID)
			expectedFile := filepath.Join(deployPath, fmt.Sprintf("alert_rule_%s_%s_%s.json", tt.conversionName, tt.conversionName, ruleUID))

			// For removed files, verify the file was deleted
			if len(tt.removedFiles) > 0 {
				_, err = os.Stat(expectedFile)
				assert.True(t, os.IsNotExist(err), "Expected file to be deleted but it still exists")
				return
			}

			// For added files, verify the file exists and has correct content
			_, err = os.Stat(expectedFile)
			assert.NoError(t, err)

			// Verify file contents
			rule := &model.ProvisionedAlertRule{}
			err = readRuleFromFile(rule, expectedFile)
			assert.NoError(t, err)

			// Verify rule properties
			assert.Equal(t, ruleUID, rule.UID)
			assert.Equal(t, tt.wantTitles, rule.Title)
			assert.Equal(t, "Test Rules", rule.RuleGroup)
			assert.Equal(t, "test-datasource", rule.Data[0].DatasourceUID)

			// Verify annotations if this test expects them
			if tt.wantAnnotations != nil {
				assert.NotNil(t, rule.Annotations, "Annotations should be present")
				for key, expectedValue := range tt.wantAnnotations {
					if key == "ConversionFile" {
						// ConversionFile contains the full path, so just check it contains the filename
						assert.Contains(t, rule.Annotations[key], expectedValue, "ConversionFile should contain the conversion file path")
					} else {
						assert.Equal(t, expectedValue, rule.Annotations[key], "Annotation %s should match expected value", key)
					}
				}
			}

			// Verify queries
			for qIdx, query := range tt.convOutput.Queries {
				assert.Contains(t, string(rule.Data[qIdx].Model), query)
			}
		})
	}
}

// testQueryExecutor is a test-specific implementation that allows mocking query results
type testDatasourceQuery struct {
	mockResponses map[string][]byte
	queryLog      []string
	datasourceLog []string
}

func newTestDatasourceQuery() *testDatasourceQuery {
	return &testDatasourceQuery{
		mockResponses: map[string][]byte{},
		queryLog:      []string{},
		datasourceLog: []string{},
	}
}

func (t *testDatasourceQuery) AddMockResponse(query string, response []byte) {
	t.mockResponses[query] = response
}

func (t *testDatasourceQuery) GetDatasource(dsName, _, _ string, _ time.Duration) (*GrafanaDatasource, error) {
	t.datasourceLog = append(t.datasourceLog, dsName)

	// For tests, always return a consistent datasource
	return &GrafanaDatasource{
		UID:  "test-uid",
		Type: "loki",
		Name: dsName,
	}, nil
}

func (t *testDatasourceQuery) ExecuteQuery(query, dsName, _, _, _, _, _, _ string, _ time.Duration) ([]byte, error) {
	t.queryLog = append(t.queryLog, query)
	t.datasourceLog = append(t.datasourceLog, dsName)

	// Return the mock response if it exists
	if resp, ok := t.mockResponses[query]; ok {
		return resp, nil
	}

	// Return a default mock response
	return []byte(`{"results":{"A":{"frames":[{"schema":{"fields":[{"name":"Time","type":"time"},{"name":"Line","type":"string"}]},"data":{"values":[[1625126400000,1625126460000],["mocked log line","another mocked log"]]}}]}}}`), nil
}

func TestIntegratorWithQueryTesting(t *testing.T) {
	tests := []struct {
		name             string
		showLogLines     bool
		showSampleValues bool
		wantLine         bool
		wantValues       bool
	}{
		{
			name:             "with log lines and sample values",
			showLogLines:     true,
			showSampleValues: true,
			wantLine:         true,
			wantValues:       true,
		},
		{
			name:             "with log lines and without sample values",
			showLogLines:     true,
			showSampleValues: false,
			wantLine:         true,
			wantValues:       false,
		},
		{
			name:             "without log lines but with sample values",
			showLogLines:     false,
			showSampleValues: true,
			wantLine:         false,
			wantValues:       true,
		},
		{
			name:             "without log lines or sample values",
			showLogLines:     false,
			showSampleValues: false,
			wantLine:         false,
			wantValues:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create test queries
			testQueries := []string{
				"{job=\"loki\"} |= \"error\"",
				"{job=\"loki\"} |= \"warning\"",
			}

			// Create temporary test directory
			testDir := filepath.Join("testdata", "test_query", tt.name)
			err := os.MkdirAll(testDir, 0o755)
			assert.NoError(t, err)
			defer os.RemoveAll(testDir)

			// Create conversion and deployment subdirectories
			convPath := filepath.Join(testDir, "conv")
			deployPath := filepath.Join(testDir, "deploy")
			err = os.MkdirAll(convPath, 0o755)
			assert.NoError(t, err)
			err = os.MkdirAll(deployPath, 0o755)
			assert.NoError(t, err)

			// Create test conversion output
			convOutput := model.ConversionOutput{
				Queries:        testQueries,
				ConversionName: "test_loki",
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Loki Rule",
					},
				},
			}

			// Create test configuration with query testing enabled
			config := model.Configuration{
				Folders: model.FoldersConfig{
					ConversionPath: convPath,
					DeploymentPath: deployPath,
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: "loki"},
					Integration: model.IntegrationConfig{
						DataSource:       "test-loki-datasource",
						FolderID:         "test-folder",
						OrgID:            1,
						TestQueries:      new(true),
						From:             "now-1h",
						To:               "now",
						ShowLogLines:     &tt.showLogLines,
						ShowSampleValues: &tt.showSampleValues,
					},
					Deployment: model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{"https://test.grafana.com"}, Timeout: "5s"},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "test_loki",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{DataSource: "test-loki-datasource", RuleGroup: "Loki Test Rules", TimeWindow: "5m"},
						},
					},
				},
			}

			// Create test conversion output file
			convBytes, err := json.Marshal(convOutput)
			assert.NoError(t, err)
			convFile := filepath.Join(convPath, "test_loki_test_file_1.json")
			err = os.WriteFile(convFile, convBytes, 0o600)
			assert.NoError(t, err)

			// Create mock query executor
			mockDatasourceQuery := newTestDatasourceQuery()

			// Add mock responses for our test queries
			mockDatasourceQuery.AddMockResponse("{job=\"loki\"} |= \"error\"", []byte(`{
				"results": {
					"A": {
						"frames": [{
							"schema": {
								"fields": [
									{"name": "Time", "type": "time"},
									{"name": "Line", "type": "string"},
									{"name": "labels", "type": "other"}
								]
							},
							"data": {
								"values": [
									[1625126400000, 1625126460000],
									["error log line", "another error log"],
									[{"job": "loki", "level": "error"}]
								]
							}
						}]
					}
				}
			}`))

			mockDatasourceQuery.AddMockResponse("{job=\"loki\"} |= \"warning\"", []byte(`{
				"results": {
					"A": {
						"frames": [{
							"schema": {
								"fields": [
									{"name": "Time", "type": "time"},
									{"name": "Line", "type": "string"},
									{"name": "labels", "type": "other"}
								]
							},
							"data": {
								"values": [
									[1625126400000, 1625126460000],
									["warning log line", "another warning log"],
									[{"job": "loki", "level": "warning"}]
								]
							}
						}]
					}
				}
			}`))

			// Create a temporary output file for capturing outputs
			outputFile, err := os.CreateTemp("", "github-output")
			assert.NoError(t, err)
			defer os.Remove(outputFile.Name())

			// Setup environment for the test
			os.Setenv("GITHUB_OUTPUT", outputFile.Name())
			defer os.Unsetenv("GITHUB_OUTPUT")

			// Set up integrator
			integrator := &Integrator{
				config:       config,
				addedFiles:   []string{convFile},
				removedFiles: []string{},
				testFiles:    []string{convFile},
			}

			// Save original executor and restore after test
			originalDatasourceQuery := DefaultDatasourceQuery
			DefaultDatasourceQuery = mockDatasourceQuery
			defer func() {
				DefaultDatasourceQuery = originalDatasourceQuery
			}()

			// Set environment variable for API token
			os.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "test-api-token")
			defer os.Unsetenv("INTEGRATOR_GRAFANA_SA_TOKEN")

			// Run integration
			err = integrator.Run()
			assert.NoError(t, err)

			// Verify alert rule file was created
			convID, _, err := summariseSigmaRules(convOutput.Rules)
			assert.NoError(t, err)
			ruleUID := getRuleUID("test_loki", convID)
			expectedFile := filepath.Join(deployPath, fmt.Sprintf("alert_rule_test_loki_test_file_1_%s.json", ruleUID))
			_, err = os.Stat(expectedFile)
			assert.NoError(t, err)
		})
	}
}

func TestIntegratorWithExploreLinkGeneration(t *testing.T) {
	tests := []struct {
		name                 string
		datasourceType       string
		query                string
		datasource           string
		wantURLContains      []string
		wantPanesContains    []string
		wantPanesNotContains []string
	}{
		{
			name:           "Loki datasource generates correct explore link",
			datasourceType: shared.Loki,
			query:          `{job="loki"} |= "error"`,
			datasource:     "test-loki-datasource",
			wantURLContains: []string{
				"https://test.grafana.com/explore",
				"schemaVersion=1",
				"orgId=1",
			},
			wantPanesContains: []string{
				`"datasource":"test-loki-datasource"`,
				`"type":"loki"`,
				`"expr":"{job=\"loki\"} |= \"error\""`,
				`"queryType":"range"`,
			},
			wantPanesNotContains: []string{
				`"query":`,
				`"metrics"`,
				`"bucketAggs"`,
				`"timeField"`,
			},
		},
		{
			name:           "Elasticsearch datasource generates correct explore link",
			datasourceType: shared.Elasticsearch,
			query:          `type:log AND (level:(ERROR OR FATAL OR CRITICAL))`,
			datasource:     "test-elasticsearch-datasource",
			wantURLContains: []string{
				"https://test.grafana.com/explore",
				"schemaVersion=1",
				"orgId=1",
			},
			wantPanesContains: []string{
				`"datasource":"test-elasticsearch-datasource"`,
				`"type":"elasticsearch"`,
				`"query":"type:log AND (level:(ERROR OR FATAL OR CRITICAL))"`,
				`"metrics":[{"type":"count","id":"1"}]`,
				`"bucketAggs":[{"type":"date_histogram"`,
				`"timeField":"@timestamp"`,
			},
			wantPanesNotContains: []string{
				`"expr":`,
				`"queryType"`,
				`"editorMode"`,
				`"direction"`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create test queries
			testQueries := []string{tt.query}

			// Create temporary test directory
			testDir := filepath.Join("testdata", "test_explore_link", tt.name)
			err := os.MkdirAll(testDir, 0o755)
			assert.NoError(t, err)
			defer os.RemoveAll(testDir)

			// Create conversion and deployment subdirectories
			convPath := filepath.Join(testDir, "conv")
			deployPath := filepath.Join(testDir, "deploy")
			err = os.MkdirAll(convPath, 0o755)
			assert.NoError(t, err)
			err = os.MkdirAll(deployPath, 0o755)
			assert.NoError(t, err)

			// Create test conversion output
			convOutput := model.ConversionOutput{
				Queries:        testQueries,
				ConversionName: "test_explore_link",
				Rules: []model.SigmaRule{
					{
						ID:    "996f8884-9144-40e7-ac63-29090ccde9a0",
						Title: "Test Explore Link Rule",
					},
				},
			}

			// Create test configuration with query testing enabled
			config := model.Configuration{
				Folders: model.FoldersConfig{
					ConversionPath: convPath,
					DeploymentPath: deployPath,
				},
				Defaults: model.ConfigBlock{
					Conversion: model.ConversionConfig{Target: tt.datasourceType},
					Integration: model.IntegrationConfig{
						DataSource:     tt.datasource,
						DataSourceType: tt.datasourceType,
						FolderID:       "test-folder",
						OrgID:          1,
						TestQueries:    new(true),
						From:           "now-1h",
						To:             "now",
					},
					Deployment: model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{"https://test.grafana.com"}, Timeout: "5s"},
				},
				Configurations: []model.NamedConfigBlock{
					{
						Name: "test_explore_link",
						ConfigBlock: model.ConfigBlock{
							Integration: model.IntegrationConfig{DataSource: tt.datasource, DataSourceType: tt.datasourceType, RuleGroup: "Explore Link Test Rules", TimeWindow: "5m"},
						},
					},
				},
			}

			// Create test conversion output file
			convBytes, err := json.Marshal(convOutput)
			assert.NoError(t, err)
			convFile := filepath.Join(convPath, "test_explore_link.json")
			err = os.WriteFile(convFile, convBytes, 0o600)
			assert.NoError(t, err)

			// Create mock query executor
			mockDatasourceQuery := newTestDatasourceQuery()

			// Add mock response for our test query
			mockDatasourceQuery.AddMockResponse(tt.query, []byte(`{
				"results": {
					"A": {
						"frames": [{
							"schema": {
								"fields": [
									{"name": "Time", "type": "time"},
									{"name": "Line", "type": "string"}
								]
							},
							"data": {
								"values": [
									[1625126400000, 1625126460000],
									["test log line", "another test log"]
								]
							}
						}]
					}
				}
			}`))

			// Create a temporary output file for capturing outputs
			outputFile, err := os.CreateTemp("", "github-output")
			assert.NoError(t, err)
			defer os.Remove(outputFile.Name())

			// Setup environment for the test
			os.Setenv("GITHUB_OUTPUT", outputFile.Name())
			defer os.Unsetenv("GITHUB_OUTPUT")

			// Set up integrator
			integrator := &Integrator{
				config:       config,
				addedFiles:   []string{convFile},
				removedFiles: []string{},
				testFiles:    []string{convFile},
			}

			// Save original executor and restore after test
			originalDatasourceQuery := DefaultDatasourceQuery
			DefaultDatasourceQuery = mockDatasourceQuery
			defer func() {
				DefaultDatasourceQuery = originalDatasourceQuery
			}()

			// Set environment variable for API token
			os.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "test-api-token")
			defer os.Unsetenv("INTEGRATOR_GRAFANA_SA_TOKEN")

			// Run integration
			err = integrator.Run()
			assert.NoError(t, err)
		})
	}
}

func TestCorrelationWindowWarnings(t *testing.T) {
	correlationRule := func(title, timespan string) model.SigmaRule {
		return model.SigmaRule{
			Title:       title,
			Correlation: map[string]any{"type": "event_count", "timespan": timespan},
		}
	}
	tests := []struct {
		name       string
		rules      []model.SigmaRule
		timeWindow time.Duration
		wantCount  int
	}{
		{
			name:       "timespan longer than window warns",
			rules:      []model.SigmaRule{correlationRule("Brute force", "15m")},
			timeWindow: 5 * time.Minute,
			wantCount:  1,
		},
		{
			name:       "timespan equal to window does not warn",
			rules:      []model.SigmaRule{correlationRule("Brute force", "5m")},
			timeWindow: 5 * time.Minute,
			wantCount:  0,
		},
		{
			name:       "timespan shorter than window does not warn",
			rules:      []model.SigmaRule{correlationRule("Brute force", "1m")},
			timeWindow: 5 * time.Minute,
			wantCount:  0,
		},
		{
			name:       "day suffix timespan is parsed",
			rules:      []model.SigmaRule{correlationRule("Slow exfil", "1d")},
			timeWindow: time.Hour,
			wantCount:  1,
		},
		{
			name:       "rule without correlation does not warn",
			rules:      []model.SigmaRule{{Title: "Plain rule"}},
			timeWindow: time.Minute,
			wantCount:  0,
		},
		{
			name: "correlation without timespan does not warn",
			rules: []model.SigmaRule{{
				Title:       "No timespan",
				Correlation: map[string]any{"type": "event_count"},
			}},
			timeWindow: time.Minute,
			wantCount:  0,
		},
		{
			name:       "unparseable timespan does not warn",
			rules:      []model.SigmaRule{correlationRule("Weird", "not-a-duration")},
			timeWindow: time.Minute,
			wantCount:  0,
		},
		{
			name: "only offending rules warn",
			rules: []model.SigmaRule{
				correlationRule("Too long", "30m"),
				correlationRule("Fine", "1m"),
				{Title: "Plain rule"},
			},
			timeWindow: 5 * time.Minute,
			wantCount:  1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			warnings := correlationWindowWarnings(tt.rules, tt.timeWindow)
			assert.Len(t, warnings, tt.wantCount)
			for _, w := range warnings {
				assert.Contains(t, w, "correlation timespan")
			}
		})
	}
}

func TestAnyTestQueriesEnabled(t *testing.T) {
	cfgWith := func(testQueries *bool) model.NamedConfigBlock {
		return model.NamedConfigBlock{Name: "c", ConfigBlock: model.ConfigBlock{Integration: model.IntegrationConfig{TestQueries: testQueries}}}
	}
	withDefaults := func(testQueries *bool, cfgs ...model.NamedConfigBlock) model.Configuration {
		return model.Configuration{
			Defaults:       model.ConfigBlock{Integration: model.IntegrationConfig{TestQueries: testQueries}},
			Configurations: cfgs,
		}
	}

	assert.False(t, AnyTestQueriesEnabled(withDefaults(nil, cfgWith(nil))), "nothing set")
	assert.True(t, AnyTestQueriesEnabled(withDefaults(nil, cfgWith(new(true)))), "enabled per configuration only")
	assert.True(t, AnyTestQueriesEnabled(withDefaults(new(true), cfgWith(nil))), "enabled by default and inherited")
	assert.False(t, AnyTestQueriesEnabled(withDefaults(new(true), cfgWith(new(false)))), "default true overridden by every configuration")
	assert.True(t, AnyTestQueriesEnabled(withDefaults(new(true), cfgWith(new(false)), cfgWith(nil))), "one configuration still inherits the default")
	assert.True(t, AnyTestQueriesEnabled(withDefaults(new(true))), "no configurations, enabled by default")
}

func TestLoadConfigContinueOnQueryTestingErrors(t *testing.T) {
	// YAML defaults value -> expected defaults.integration.continue_on_query_testing_errors. The removed
	// CONTINUE_ON_QUERY_TESTING_ERRORS variable is set in every case and must be ignored.
	cases := []struct {
		name     string
		yamlLine string
		want     *bool
	}{
		{name: "YAML true is kept", yamlLine: "    continue_on_query_testing_errors: true\n", want: new(true)},
		{name: "YAML false is kept", yamlLine: "    continue_on_query_testing_errors: false\n", want: new(false)},
		{name: "unset YAML defaults to true", want: new(true)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configFile, err := os.CreateTemp(".", "test_continue_on_query_testing_errors_*.yml")
			require.NoError(t, err)
			t.Cleanup(func() { os.Remove(configFile.Name()) })
			deployDir, err := os.MkdirTemp(".", "test-continue-on-error-*")
			require.NoError(t, err)
			t.Cleanup(func() { os.RemoveAll(deployDir) })
			_, err = configFile.WriteString("version: 2\nfolders:\n  conversion_path: conversions\n  deployment_path: \"" + deployDir + "\"\n" +
				"defaults:\n  integration:\n    data_source: ds\n" + tc.yamlLine)
			require.NoError(t, err)
			require.NoError(t, configFile.Close())

			t.Setenv("INTEGRATOR_CONFIG_PATH", configFile.Name())
			t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-test-token")
			t.Setenv("CHANGED_FILES", "")
			t.Setenv("DELETED_FILES", "")
			t.Setenv("MANUAL_FILES", "")
			t.Setenv("ALL_RULES", "false")
			t.Setenv("TEST_FILES", "")
			t.Setenv("CONTINUE_ON_QUERY_TESTING_ERRORS", "true")

			i := NewIntegrator()
			require.NoError(t, i.LoadConfig())
			assert.Equal(t, tc.want, i.config.Defaults.Integration.ContinueOnQueryTestingErrors)
		})
	}
}

func TestLoadConfigRequiresResolvableFolderAndOrg(t *testing.T) {
	tests := []struct {
		name      string
		defaults  string // lines under defaults.integration
		configs   string // the configurations list items
		wantError []string
	}{
		{
			name:     "set in defaults",
			defaults: "    folder_id: XXXX\n    org_id: 1\n",
			configs:  "  - name: a\n    conversion:\n      input: x\n",
		},
		{
			name:     "set only per configuration",
			defaults: "    data_source: ds\n",
			configs:  "  - name: a\n    conversion:\n      input: x\n    integration:\n      folder_id: F\n      org_id: 2\n",
		},
		{
			name:     "configuration overrides the defaults",
			defaults: "    folder_id: XXXX\n    org_id: 1\n",
			configs:  "  - name: a\n    conversion:\n      input: x\n    integration:\n      folder_id: F\n      org_id: 2\n",
		},
		{
			name:      "nothing set anywhere",
			defaults:  "    data_source: ds\n",
			configs:   "  - name: a\n    conversion:\n      input: x\n",
			wantError: []string{`configuration "a" has no folder_id`, `configuration "a" has no org_id`},
		},
		{
			name:      "only the configuration without a destination is reported",
			defaults:  "    data_source: ds\n",
			configs:   "  - name: ok\n    conversion:\n      input: x\n    integration:\n      folder_id: F\n      org_id: 2\n  - name: missing_org\n    conversion:\n      input: y\n    integration:\n      folder_id: F\n",
			wantError: []string{`configuration "missing_org" has no org_id`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			configFile, err := os.CreateTemp(".", "test_destination_*.yml")
			require.NoError(t, err)
			t.Cleanup(func() { os.Remove(configFile.Name()) })
			deployDir, err := os.MkdirTemp(".", "test-destination-*")
			require.NoError(t, err)
			t.Cleanup(func() { os.RemoveAll(deployDir) })
			_, err = configFile.WriteString("version: 2\nfolders:\n  conversion_path: conversions\n  deployment_path: \"" + deployDir + "\"\n" +
				"defaults:\n  integration:\n" + tc.defaults + "configurations:\n" + tc.configs)
			require.NoError(t, err)
			require.NoError(t, configFile.Close())

			t.Setenv("INTEGRATOR_CONFIG_PATH", configFile.Name())
			t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-test-token")
			t.Setenv("CHANGED_FILES", "")
			t.Setenv("DELETED_FILES", "")
			t.Setenv("MANUAL_FILES", "")
			t.Setenv("ALL_RULES", "false")
			t.Setenv("TEST_FILES", "")

			err = NewIntegrator().LoadConfig()
			if len(tc.wantError) == 0 {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, want := range tc.wantError {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

// writeFilterTestConfig writes a v2 config file with the aws_cloudtrail and github_audit
// configurations and returns its path along with the conversion and deployment
// directories. aws_cloudtrail sets its own from/to; github_audit sets test_queries: true.
func writeFilterTestConfig(t *testing.T) (configPath, convDir, deployDir string) {
	t.Helper()
	configFile, err := os.CreateTemp(".", "test_config_filter_*.yml")
	require.NoError(t, err)
	t.Cleanup(func() { os.Remove(configFile.Name()) })
	convDir, err = os.MkdirTemp(".", "test-filter-conv-*")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(convDir) })
	deployDir, err = os.MkdirTemp(".", "test-filter-deploy-*")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(deployDir) })

	_, err = configFile.WriteString("version: 2\nfolders:\n  conversion_path: \"" + convDir + "\"\n  deployment_path: \"" + deployDir + "\"\n" +
		"defaults:\n  integration:\n    data_source: ds\n    folder_id: XXXX\n    org_id: 1\n    test_queries: true\n" +
		"configurations:\n" +
		"  - name: aws_cloudtrail\n    conversion:\n      input: \"rules/aws/*\"\n    integration:\n      from: now-24h\n      to: now-1h\n" +
		"  - name: github_audit\n    conversion:\n      input: \"rules/github/*\"\n    integration:\n      test_queries: true\n")
	require.NoError(t, err)
	require.NoError(t, configFile.Close())
	return configFile.Name(), convDir, deployDir
}

func TestLoadConfigConfigurationFilter(t *testing.T) {
	tests := []struct {
		name        string
		filter      string
		allRules    bool
		filesOnDisk []string // created in the conversion directory, for the allRules walk
		changed     []string // base names, joined with the conversion directory
		deleted     []string
		testFiles   []string
		wantAdd     []string
		wantDel     []string
		wantTest    []string
		wantErr     string // substring match; empty means success
	}{
		{
			name:      "no filter keeps all files",
			filter:    "",
			changed:   []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			deleted:   []string{"aws_cloudtrail_c.json", "github_audit_d.json"},
			testFiles: []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			wantAdd:   []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			wantDel:   []string{"aws_cloudtrail_c.json", "github_audit_d.json"},
			wantTest:  []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
		},
		{
			name:      "single name filters changed, test and removed files",
			filter:    "aws_cloudtrail",
			changed:   []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			deleted:   []string{"aws_cloudtrail_c.json", "github_audit_d.json"},
			testFiles: []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			wantAdd:   []string{"aws_cloudtrail_a.json"},
			wantDel:   []string{"aws_cloudtrail_c.json"},
			wantTest:  []string{"aws_cloudtrail_a.json"},
		},
		{
			name:      "multiple names keep both configurations' files",
			filter:    "aws_cloudtrail github_audit",
			changed:   []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			deleted:   []string{"aws_cloudtrail_c.json", "github_audit_d.json"},
			testFiles: []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			wantAdd:   []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			wantDel:   []string{"aws_cloudtrail_c.json", "github_audit_d.json"},
			wantTest:  []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
		},
		{
			name:    "unknown name errors and lists the valid names",
			filter:  "aws_cloudtrail bogus",
			wantErr: `unknown configuration "bogus" in CONFIGURATION_FILTER (valid configurations: aws_cloudtrail, github_audit)`,
		},
		{
			name:        "all rules walk only includes the selected configurations' files",
			filter:      "github_audit",
			allRules:    true,
			filesOnDisk: []string{"aws_cloudtrail_a.json", "github_audit_b.json"},
			wantAdd:     []string{"github_audit_b.json"},
			wantDel:     []string{},
			wantTest:    []string{"github_audit_b.json"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			configPath, convDir, _ := writeFilterTestConfig(t)

			join := func(names []string) []string {
				paths := make([]string, len(names))
				for idx, name := range names {
					paths[idx] = filepath.Join(convDir, name)
				}
				return paths
			}
			for _, name := range tc.filesOnDisk {
				require.NoError(t, os.WriteFile(filepath.Join(convDir, name), []byte("{}"), 0o600))
			}

			t.Setenv("INTEGRATOR_CONFIG_PATH", configPath)
			t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-test-token")
			t.Setenv("CHANGED_FILES", strings.Join(join(tc.changed), " "))
			t.Setenv("DELETED_FILES", strings.Join(join(tc.deleted), " "))
			t.Setenv("TEST_FILES", strings.Join(join(tc.testFiles), " "))
			t.Setenv("MANUAL_FILES", "")
			t.Setenv("CONFIGURATION_FILTER", tc.filter)
			if tc.allRules {
				t.Setenv("ALL_RULES", "true")
			} else {
				t.Setenv("ALL_RULES", "false")
			}

			i := NewIntegrator()
			err := i.LoadConfig()
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, join(tc.wantAdd), i.addedFiles)
			assert.Equal(t, join(tc.wantDel), i.removedFiles)
			assert.Equal(t, join(tc.wantTest), i.testFiles)

			// The filter scopes file selection only; it must not mutate the
			// configuration list, which the orphan cleanup in DoCleanup depends on.
			configNames := make([]string, 0, len(i.config.Configurations))
			for _, cfg := range i.config.Configurations {
				configNames = append(configNames, cfg.Name)
			}
			assert.Equal(t, []string{"aws_cloudtrail", "github_audit"}, configNames)
		})
	}
}

func TestConfigurationFilterCleanupPreservesUnselectedFiles(t *testing.T) {
	tests := []struct {
		name          string
		filter        string
		wantSurviving []string // conversion file base names that must exist after cleanup
		wantDeleted   []string // conversion file base names that must be removed by cleanup
	}{
		{
			name:          "filtered run preserves unselected configurations' files",
			filter:        "github_audit",
			wantSurviving: []string{"aws_cloudtrail_rule.json", "github_audit_rule.json"},
			wantDeleted:   []string{"ghost_rule.json"},
		},
		{
			name:          "unfiltered run cleans only true orphans",
			filter:        "",
			wantSurviving: []string{"aws_cloudtrail_rule.json", "github_audit_rule.json"},
			wantDeleted:   []string{"ghost_rule.json"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			configPath, convDir, deployDir := writeFilterTestConfig(t)

			// One conversion file per name: two belonging to configurations in the
			// config, one ("ghost") whose configuration is genuinely absent. Each gets
			// a deployment file referencing it, so the deployment orphan check follows
			// the conversion cleanup's outcome.
			for _, name := range []string{"aws_cloudtrail", "github_audit", "ghost"} {
				convObject := model.ConversionOutput{
					ConversionName: name,
					Queries:        []string{"{job=`test`} | json"},
					Rules:          []model.SigmaRule{{ID: "996f8884-9144-40e7-ac63-29090ccde9a0", Title: "Rule"}},
				}
				convBytes, err := json.Marshal(convObject)
				require.NoError(t, err)
				convFile := filepath.Join(convDir, name+"_rule.json")
				require.NoError(t, os.WriteFile(convFile, convBytes, 0o600))

				rule := &model.ProvisionedAlertRule{
					UID:         "deadbeef",
					Title:       "Rule",
					RuleGroup:   "Test Rules",
					Annotations: map[string]string{"ConversionFile": convFile},
				}
				deployFile := filepath.Join(deployDir, "alert_rule_"+name+"_rule_deadbeef.json")
				require.NoError(t, writeRuleToFile(rule, deployFile, false))
			}

			t.Setenv("INTEGRATOR_CONFIG_PATH", configPath)
			t.Setenv("CHANGED_FILES", "")
			t.Setenv("DELETED_FILES", "")
			t.Setenv("TEST_FILES", "")
			t.Setenv("MANUAL_FILES", "")
			t.Setenv("ALL_RULES", "false")
			t.Setenv("CONFIGURATION_FILTER", tc.filter)

			i := NewIntegrator()
			require.NoError(t, i.LoadConfig())
			require.NoError(t, i.DoCleanup())

			for _, name := range tc.wantSurviving {
				base := strings.TrimSuffix(name, ".json")
				assert.FileExists(t, filepath.Join(convDir, name))
				assert.FileExists(t, filepath.Join(deployDir, "alert_rule_"+base+"_deadbeef.json"))
			}
			for _, name := range tc.wantDeleted {
				base := strings.TrimSuffix(name, ".json")
				assert.NoFileExists(t, filepath.Join(convDir, name))
				assert.NoFileExists(t, filepath.Join(deployDir, "alert_rule_"+base+"_deadbeef.json"))
			}
		})
	}
}

func TestLoadConfigSkipQueryTesting(t *testing.T) {
	tests := []struct {
		name         string
		env          string
		wantDefaults *bool
		wantTested   *bool // configuration that sets test_queries: true
		wantUnset    *bool // configuration that does not set test_queries
	}{
		{name: "unset leaves the test_queries settings alone", env: "", wantDefaults: new(true), wantTested: new(true), wantUnset: nil},
		{name: "true forces all query testing off", env: "true", wantDefaults: new(false), wantTested: new(false), wantUnset: new(false)},
		{name: "TRUE is case-insensitive", env: "TRUE", wantDefaults: new(false), wantTested: new(false), wantUnset: new(false)},
		{name: "false leaves the test_queries settings alone", env: "false", wantDefaults: new(true), wantTested: new(true), wantUnset: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// github_audit sets test_queries: true explicitly; aws_cloudtrail leaves it unset
			configPath, _, _ := writeFilterTestConfig(t)

			t.Setenv("INTEGRATOR_CONFIG_PATH", configPath)
			t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-test-token")
			t.Setenv("CHANGED_FILES", "")
			t.Setenv("DELETED_FILES", "")
			t.Setenv("TEST_FILES", "")
			t.Setenv("MANUAL_FILES", "")
			t.Setenv("ALL_RULES", "false")
			t.Setenv("INTEGRATOR_SKIP_QUERY_TESTING", tc.env)

			i := NewIntegrator()
			require.NoError(t, i.LoadConfig())
			assert.Equal(t, tc.wantDefaults, i.config.Defaults.Integration.TestQueries)
			assert.Equal(t, tc.wantUnset, i.config.Configurations[0].Integration.TestQueries)
			assert.Equal(t, tc.wantTested, i.config.Configurations[1].Integration.TestQueries)
		})
	}
}

func TestLoadConfigQueryTimeWindow(t *testing.T) {
	tests := []struct {
		name     string
		env      string
		wantFrom string
		wantTo   string
		wantErr  string // substring match; empty means success
	}{
		{name: "unset uses the default one-hour window", env: "", wantFrom: "now-1h", wantTo: "now"},
		{name: "valid window overrides the defaults", env: "6h", wantFrom: "now-6h", wantTo: "now"},
		{name: "window with a day unit", env: "1d12h", wantFrom: "now-1d12h", wantTo: "now"},
		{name: "invalid duration errors", env: "6x", wantErr: `invalid INTEGRATOR_QUERY_TIME_WINDOW "6x"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// aws_cloudtrail sets its own from/to, which must win over the env override
			configPath, _, _ := writeFilterTestConfig(t)

			t.Setenv("INTEGRATOR_CONFIG_PATH", configPath)
			t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-test-token")
			t.Setenv("CHANGED_FILES", "")
			t.Setenv("DELETED_FILES", "")
			t.Setenv("TEST_FILES", "")
			t.Setenv("MANUAL_FILES", "")
			t.Setenv("ALL_RULES", "false")
			t.Setenv("INTEGRATOR_QUERY_TIME_WINDOW", tc.env)

			i := NewIntegrator()
			err := i.LoadConfig()
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantFrom, i.config.Defaults.Integration.From)
			assert.Equal(t, tc.wantTo, i.config.Defaults.Integration.To)
			// The per-configuration from/to still takes precedence over the override
			assert.Equal(t, "now-24h", i.config.Configurations[0].Integration.From)
			assert.Equal(t, "now-1h", i.config.Configurations[0].Integration.To)
		})
	}
}

// captureStdout returns everything fn writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	fn()
	require.NoError(t, w.Close())
	out, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(out)
}

func TestConvertToAlertWarnsWhenEvaluationIntervalExceedsTimeWindow(t *testing.T) {
	const warning = "is longer than the time window"
	tests := []struct {
		name        string
		timeWindow  string
		interval    string
		wantWarning bool
	}{
		{"interval longer than window warns", "5m", "1h", true},
		{"interval equal to window does not warn", "5m", "5m", false},
		{"interval shorter than window does not warn", "30m", "1m", false},
		{"unset interval follows the window and does not warn", "30m", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := model.NamedConfigBlock{
				Name: "conv",
				ConfigBlock: model.ConfigBlock{
					Conversion:  model.ConversionConfig{Target: "generic"},
					Integration: model.IntegrationConfig{DataSource: "generic_uid", RuleGroup: "g", TimeWindow: tt.timeWindow, EvaluationInterval: tt.interval},
				},
			}
			var err error
			out := captureStdout(t, func() {
				err = NewIntegrator().ConvertToAlert(&model.ProvisionedAlertRule{UID: "9d3e4f20"}, []string{"DO MY QUERY"}, "Alert", cfg, "conv.json", "alert.json", model.ConversionOutput{})
			})
			require.NoError(t, err)
			if tt.wantWarning {
				assert.Contains(t, out, warning)
				assert.Contains(t, out, tt.interval)
			} else {
				assert.NotContains(t, out, warning)
			}
		})
	}
}
