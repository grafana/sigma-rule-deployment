package querytest

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/grafana/sigma-rule-deployment/shared"
)

const contactPointsPath = "api/v1/provisioning/contact-points"

type grafanaContactPoint struct {
	Name string `json:"name"`
}

type contactPointLookup struct {
	names map[string]struct{}
	err   error
}

// validateContactPoints checks that every configured contact_point exists on each
// target Grafana instance for configurations that have test_queries enabled.
// It reuses the same test_queries gating (including skip_query_testing),
// CONFIGURATION_FILTER, and per-instance token resolution as query testing.
func (qt *QueryTester) validateContactPoints() error {
	tokens, err := shared.ParseGrafanaTokens(os.Getenv("INTEGRATOR_GRAFANA_SA_TOKEN"))
	if err != nil {
		return fmt.Errorf("invalid Grafana SA token: %w", err)
	}

	var selectedConfigs map[string]bool
	if filter := strings.Fields(strings.TrimSpace(os.Getenv("CONFIGURATION_FILTER"))); len(filter) > 0 {
		selectedConfigs = make(map[string]bool, len(filter))
		for _, name := range filter {
			selectedConfigs[name] = true
		}
	}

	cache := make(map[string]contactPointLookup)
	var problems []string

	for _, cfg := range qt.config.Configurations {
		if len(selectedConfigs) > 0 && !selectedConfigs[cfg.Name] {
			continue
		}
		if !shared.GetConfigBool(cfg.Integration.TestQueries, qt.config.Defaults.Integration.TestQueries) {
			continue
		}

		contactPoint, _ := shared.GetConfigStringPtr(cfg.Integration.ContactPoint, qt.config.Defaults.Integration.ContactPoint)
		if contactPoint == "" {
			continue
		}

		instances := cfg.Deployment.GrafanaInstance.WithDefault(qt.config.Defaults.Deployment.GrafanaInstance)
		if len(instances) == 0 {
			problems = append(problems, fmt.Sprintf(
				"configuration %q has no Grafana instance to validate contact point %q against: set grafana_instance in defaults.deployment or in the configuration's deployment block",
				cfg.Name, contactPoint,
			))
			continue
		}

		timeout := shared.ParseDurationOrDefault(cfg.Deployment.Timeout, qt.timeout)
		for _, instance := range instances {
			key := shared.NormalizeBaseURL(instance)
			lookup, ok := cache[key]
			if !ok {
				token, tokenErr := tokens.For(instance)
				if tokenErr != nil {
					lookup = contactPointLookup{err: tokenErr}
				} else {
					names, fetchErr := listContactPoints(instance, token, timeout)
					lookup = contactPointLookup{names: names, err: fetchErr}
				}
				cache[key] = lookup
			}

			if lookup.err != nil {
				problems = append(problems, fmt.Sprintf("configuration %q: %v", cfg.Name, lookup.err))
				continue
			}

			if _, exists := lookup.names[contactPoint]; !exists {
				problems = append(problems, fmt.Sprintf("configuration %q: contact point %q does not exist on %s", cfg.Name, contactPoint, instance))
			}
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("contact point validation failed: %s", strings.Join(problems, "; "))
	}

	return nil
}

// listContactPoints fetches the names of all contact points from a Grafana instance.
func listContactPoints(baseURL, apiKey string, timeout time.Duration) (map[string]struct{}, error) {
	client := shared.NewGrafanaClient(baseURL, apiKey, "sigma-rule-deployment/integrator", timeout)

	resp, err := client.Get(context.Background(), contactPointsPath)
	if err != nil {
		return nil, fmt.Errorf("failed to get contact points from %s: %w", baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		responseData, _ := shared.ReadResponseBody(resp)
		return nil, fmt.Errorf(
			"HTTP error getting contact points from %s: %s (check that the service account has permission to read contact points, such as Alerting: Contact Point Reader or Alerting: Write via Provisioning API), Response: %s",
			baseURL, resp.Status, strings.TrimSpace(string(responseData)),
		)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusBadRequest {
		responseData, _ := shared.ReadResponseBody(resp)
		return nil, fmt.Errorf("HTTP error getting contact points from %s: %s, Response: %s", baseURL, resp.Status, strings.TrimSpace(string(responseData)))
	}

	var contactPoints []grafanaContactPoint
	if err := shared.ReadJSONResponse(resp, &contactPoints); err != nil {
		return nil, fmt.Errorf("failed to parse contact points from %s: %w", baseURL, err)
	}

	names := make(map[string]struct{}, len(contactPoints))
	for _, cp := range contactPoints {
		names[cp.Name] = struct{}{}
	}
	return names, nil
}
