package querytest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/sigma-rule-deployment/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newContactPointsServer(t *testing.T, names []string, wantToken string, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			calls.Add(1)
		}
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v1/provisioning/contact-points", r.URL.Path)
		if wantToken != "" {
			assert.Equal(t, "Bearer "+wantToken, r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		resp := make([]map[string]string, 0, len(names))
		for _, name := range names {
			resp = append(resp, map[string]string{"name": name})
		}
		assert.NoError(t, json.NewEncoder(w).Encode(resp))
	}))
	t.Cleanup(server.Close)
	return server
}

//nolint:gosec // G101: the tokens are fakes
func TestValidateContactPoints(t *testing.T) {
	t.Run("existing contact point passes", func(t *testing.T) {
		var calls atomic.Int32
		server := newContactPointsServer(t, []string{"grafana-default-email", "security-slack"}, "my-token", &calls)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
				Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "conv",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("security-slack")},
					},
				},
			},
		}
		require.NoError(t, NewQueryTester(cfg, nil, time.Second).validateContactPoints())
		assert.Equal(t, int32(1), calls.Load())
	})

	t.Run("contact point inherited from defaults is validated", func(t *testing.T) {
		var calls atomic.Int32
		server := newContactPointsServer(t, []string{"default-cp"}, "my-token", &calls)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{
					TestQueries:  new(true),
					ContactPoint: new("default-cp"),
				},
				Deployment: model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{{Name: "conv"}},
		}
		require.NoError(t, NewQueryTester(cfg, nil, time.Second).validateContactPoints())
		assert.Equal(t, int32(1), calls.Load())
	})

	t.Run("per-config override validates the overridden contact point", func(t *testing.T) {
		server := newContactPointsServer(t, []string{"custom-cp"}, "my-token", nil)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{
					TestQueries:  new(true),
					ContactPoint: new("missing-default"),
				},
				Deployment: model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "conv",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("custom-cp")},
					},
				},
			},
		}
		require.NoError(t, NewQueryTester(cfg, nil, time.Second).validateContactPoints())
	})

	t.Run("unset or empty contact_point makes no HTTP request", func(t *testing.T) {
		var calls atomic.Int32
		server := newContactPointsServer(t, nil, "", &calls)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{
					TestQueries:  new(true),
					ContactPoint: new("default-cp"),
				},
				Deployment: model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "cleared",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("")},
					},
				},
			},
		}
		require.NoError(t, NewQueryTester(cfg, nil, time.Second).validateContactPoints())
		assert.Zero(t, calls.Load())

		unsetCfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
				Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{{Name: "plain"}},
		}
		require.NoError(t, NewQueryTester(unsetCfg, nil, time.Second).validateContactPoints())
		assert.Zero(t, calls.Load())
	})

	t.Run("missing contact point and trailing space fail validation", func(t *testing.T) {
		server := newContactPointsServer(t, []string{"security-slack"}, "my-token", nil)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
				Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "typo",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("security-slak")},
					},
				},
				{
					Name: "trailing_space",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("security-slack ")},
					},
				},
			},
		}
		err := NewQueryTester(cfg, nil, time.Second).validateContactPoints()
		require.Error(t, err)
		assert.ErrorContains(t, err, `configuration "typo": contact point "security-slak" does not exist`)
		assert.ErrorContains(t, err, `configuration "trailing_space": contact point "security-slack " does not exist`)
	})

	t.Run("empty contact points list fails validation", func(t *testing.T) {
		server := newContactPointsServer(t, []string{}, "my-token", nil)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
				Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "conv",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("security-slack")},
					},
				},
			},
		}
		err := NewQueryTester(cfg, nil, time.Second).validateContactPoints()
		require.Error(t, err)
		assert.ErrorContains(t, err, `contact point "security-slack" does not exist`)
	})

	t.Run("test_queries false skips contact point validation", func(t *testing.T) {
		var calls atomic.Int32
		server := newContactPointsServer(t, []string{}, "my-token", &calls)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
				Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "skipped",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{
							TestQueries:  new(false),
							ContactPoint: new("does-not-exist"),
						},
					},
				},
			},
		}
		require.NoError(t, NewQueryTester(cfg, nil, time.Second).validateContactPoints())
		assert.Zero(t, calls.Load())
	})

	t.Run("CONFIGURATION_FILTER restricts validation to selected configurations", func(t *testing.T) {
		var selectedCalls, otherCalls atomic.Int32
		selectedServer := newContactPointsServer(t, []string{"selected-cp"}, "my-token", &selectedCalls)
		otherServer := newContactPointsServer(t, []string{}, "my-token", &otherCalls)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")
		t.Setenv("CONFIGURATION_FILTER", "selected")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "selected",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("selected-cp")},
						Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{selectedServer.URL}},
					},
				},
				{
					Name: "other",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("missing-cp")},
						Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{otherServer.URL}},
					},
				},
			},
		}
		require.NoError(t, NewQueryTester(cfg, nil, time.Second).validateContactPoints())
		assert.Equal(t, int32(1), selectedCalls.Load())
		assert.Zero(t, otherCalls.Load())
	})

	t.Run("caches contact point list per normalized Grafana instance URL", func(t *testing.T) {
		var calls atomic.Int32
		server := newContactPointsServer(t, []string{"cp-a", "cp-b"}, "my-token", &calls)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "a",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("cp-a")},
						Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
					},
				},
				{
					Name: "b",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("cp-b")},
						Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{strings.ToUpper(server.URL) + "/"}},
					},
				},
			},
		}
		require.NoError(t, NewQueryTester(cfg, nil, time.Second).validateContactPoints())
		assert.Equal(t, int32(1), calls.Load())
	})

	t.Run("per-instance tokens are used and missing contact point on one instance fails", func(t *testing.T) {
		serverA := newContactPointsServer(t, []string{"shared-cp"}, "glsa_token_a", nil)
		serverB := newContactPointsServer(t, []string{"other-cp"}, "glsa_token_b", nil)
		tokenJSON := fmt.Sprintf(`{%q: "glsa_token_a", %q: "glsa_token_b"}`, serverA.URL, serverB.URL)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", tokenJSON)

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
				Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{serverA.URL, serverB.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "multi",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("shared-cp")},
					},
				},
			},
		}
		err := NewQueryTester(cfg, nil, time.Second).validateContactPoints()
		require.Error(t, err)
		assert.ErrorContains(t, err, `configuration "multi": contact point "shared-cp" does not exist on `+serverB.URL)
		assert.NotContains(t, err.Error(), serverA.URL)
		assert.NotContains(t, err.Error(), "glsa_")
	})

	t.Run("permission error mentions contact point reader role", func(t *testing.T) {
		for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
			t.Run(http.StatusText(status), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(status)
					fmt.Fprint(w, `{"message":"Access denied"}`)
				}))
				t.Cleanup(server.Close)
				t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "glsa_secret_token")

				cfg := model.Configuration{
					Defaults: model.ConfigBlock{
						Integration: model.IntegrationConfig{TestQueries: new(true)},
						Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
					},
					Configurations: []model.NamedConfigBlock{
						{
							Name: "conv",
							ConfigBlock: model.ConfigBlock{
								Integration: model.IntegrationConfig{ContactPoint: new("security-slack")},
							},
						},
					},
				}
				err := NewQueryTester(cfg, nil, time.Second).validateContactPoints()
				require.Error(t, err)
				assert.ErrorContains(t, err, "Alerting: Contact Point Reader")
				assert.NotContains(t, err.Error(), "glsa_")
			})
		}
	})

	t.Run("server error fails validation", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"message":"internal error"}`)
		}))
		t.Cleanup(server.Close)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
				Deployment:  model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "conv",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("security-slack")},
					},
				},
			},
		}
		err := NewQueryTester(cfg, nil, time.Second).validateContactPoints()
		require.Error(t, err)
		assert.ErrorContains(t, err, "500 Internal Server Error")
	})

	t.Run("missing grafana_instance fails validation", func(t *testing.T) {
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "my-token")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{TestQueries: new(true)},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "conv",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("security-slack")},
					},
				},
			},
		}
		err := NewQueryTester(cfg, nil, time.Second).validateContactPoints()
		require.Error(t, err)
		assert.ErrorContains(t, err, `configuration "conv" has no Grafana instance`)
	})
}

func TestRunValidatesContactPointsBeforeQueryTesting(t *testing.T) {
	t.Run("missing contact point fails Run even when continue_on_query_testing_errors is true", func(t *testing.T) {
		var queryCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/v1/provisioning/contact-points" {
				fmt.Fprint(w, `[{"name":"real-cp"}]`)
				return
			}
			queryCalls.Add(1)
			fmt.Fprint(w, `{}`)
		}))
		t.Cleanup(server.Close)
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "local-fixture")

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{
					TestQueries:                  new(true),
					ContinueOnQueryTestingErrors: new(true),
					DataSource:                   "logs",
				},
				Deployment: model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "conv",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("missing-cp")},
					},
				},
			},
		}

		err := NewQueryTester(cfg, []string{"does-not-exist.json"}, time.Second).Run()
		require.Error(t, err)
		assert.ErrorContains(t, err, `contact point "missing-cp" does not exist`)
		assert.Zero(t, queryCalls.Load(), "query requests should not run when contact point validation fails")
	})

	t.Run("valid contact point allows Run to complete query testing", func(t *testing.T) {
		var cpCalls, dsCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.URL.Path == "/api/v1/provisioning/contact-points":
				cpCalls.Add(1)
				fmt.Fprint(w, `[{"name":"security-slack"}]`)
			case r.Method == http.MethodGet:
				dsCalls.Add(1)
				fmt.Fprint(w, `{"uid":"logs","type":"loki"}`)
			default:
				fmt.Fprint(w, `{"results":{}}`)
			}
		}))
		t.Cleanup(server.Close)

		dir := t.TempDir()
		t.Chdir(dir)
		input := "conv_rule.json"
		output := filepath.Join(dir, "results.json")
		require.NoError(t, os.WriteFile(input, []byte(`{"conversion_name":"conv","queries":["{job=\"test\"}"]}`), 0o600))
		t.Setenv("INTEGRATOR_GRAFANA_SA_TOKEN", "local-fixture")
		t.Setenv("GITHUB_OUTPUT", filepath.Join(dir, "github-output"))
		t.Setenv("TEST_QUERY_RESULTS_FILE", output)

		cfg := model.Configuration{
			Defaults: model.ConfigBlock{
				Integration: model.IntegrationConfig{
					TestQueries: new(true),
					DataSource:  "logs",
				},
				Deployment: model.DeploymentConfig{GrafanaInstance: model.GrafanaInstances{server.URL}},
			},
			Configurations: []model.NamedConfigBlock{
				{
					Name: "conv",
					ConfigBlock: model.ConfigBlock{
						Integration: model.IntegrationConfig{ContactPoint: new("security-slack")},
					},
				},
			},
		}

		require.NoError(t, NewQueryTester(cfg, []string{input}, time.Second).Run())
		assert.Equal(t, int32(1), cpCalls.Load())
		assert.Equal(t, int32(1), dsCalls.Load())
	})
}
