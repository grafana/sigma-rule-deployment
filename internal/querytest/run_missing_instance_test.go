package querytest

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/grafana/sigma-rule-deployment/internal/model"
	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/require"
)

func TestRunChecksMissingInstanceForConversionsWithQueries(t *testing.T) {
	for _, tc := range []struct {
		name      string
		badOutput string
		wantError bool
	}{
		{name: "configuration with no queries", badOutput: `{"conversion_name":"missing","queries":[]}`},
		{name: "configuration with queries", badOutput: `{"conversion_name":"missing","queries":["{job=\"test\"}"]}`, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			good := "good.json"
			bad := "bad.json"
			results := filepath.Join(dir, "results.json")
			require.NoError(t, os.WriteFile(good, []byte(`{"conversion_name":"good","queries":["{job=\"test\"}"]}`), 0o600))
			require.NoError(t, os.WriteFile(bad, []byte(tc.badOutput), 0o600))
			t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "test-token")
			t.Setenv("TEST_QUERY_RESULTS_FILE", results)
			t.Setenv("GITHUB_OUTPUT", filepath.Join(dir, "github-output"))

			const instance = "https://grafana.example"
			httpmock.Activate(t)
			httpmock.RegisterResponder(http.MethodGet, instance+"/api/datasources/uid/logs",
				httpmock.NewStringResponder(http.StatusOK, `{"uid":"logs","type":"loki"}`))
			httpmock.RegisterResponder(http.MethodPost, instance+"/api/ds/query",
				httpmock.NewStringResponder(http.StatusOK, `{"results":{}}`))

			config := model.Configuration{
				Defaults: model.ConfigBlock{Integration: model.IntegrationConfig{
					TestQueries: new(true), ContinueOnQueryTestingErrors: new(true), DataSource: "logs",
				}},
				Configurations: []model.NamedConfigBlock{
					{Name: "good", ConfigBlock: model.ConfigBlock{
						Deployment: model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{instance}},
					}},
					{Name: "missing"},
				},
			}
			err := NewQueryTester(config, []string{good, bad}, time.Second).Run()
			require.Equal(t, 1, httpmock.GetCallCountInfo()["POST "+instance+"/api/ds/query"])
			if tc.wantError {
				require.ErrorContains(t, err, `configuration "missing" has no Grafana instance`)
				return
			}
			require.NoError(t, err)
			require.FileExists(t, results)
		})
	}
}
