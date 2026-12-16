package querytest

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/grafana/sigma-rule-deployment/internal/integrate"
	"github.com/grafana/sigma-rule-deployment/internal/model"
	"github.com/grafana/sigma-rule-deployment/shared"
)

// QueryTester handles testing queries against Grafana datasources
type QueryTester struct {
	config    model.Configuration
	testFiles []string
	timeout   time.Duration
}

// NewQueryTester creates a new QueryTester instance
func NewQueryTester(config model.Configuration, testFiles []string, timeout time.Duration) *QueryTester {
	return &QueryTester{
		config:    config,
		testFiles: testFiles,
		timeout:   timeout,
	}
}

// validateTokens checks the Grafana tokens are usable before any query is tested: they parse, and
// when they are per instance, every instance of a configuration that tests queries has one.
// It is a configuration error, so it isn't affected by continue_on_query_testing_errors.
func (qt *QueryTester) validateTokens() error {
	tokens, err := shared.ParseGrafanaTokens(os.Getenv("INTEGRATOR_GRAFANA_SA_TOKEN"))
	if err != nil {
		return fmt.Errorf("invalid Grafana SA token: %w", err)
	}
	if !tokens.IsSet() {
		return nil
	}
	for _, cfg := range qt.config.Configurations {
		if !shared.GetConfigBool(cfg.Integration.TestQueries, qt.config.Defaults.Integration.TestQueries) {
			continue
		}
		for _, instance := range cfg.Deployment.GrafanaInstance.WithDefault(qt.config.Defaults.Deployment.GrafanaInstance) {
			if _, err := tokens.For(instance); err != nil {
				return fmt.Errorf("configuration %q: %w", cfg.Name, err)
			}
		}
	}
	return nil
}

func resolveQueryInstances(cfg model.NamedConfigBlock, defaults model.ConfigBlock) (model.GrafanaInstances, error) {
	grafanaInstances := cfg.Deployment.GrafanaInstance.WithDefault(defaults.Deployment.GrafanaInstance)
	if len(grafanaInstances) == 0 {
		return nil, fmt.Errorf("configuration %q has no Grafana instance to test queries against: set grafana_instance in defaults.deployment or in the configuration's deployment block", cfg.Name)
	}
	return grafanaInstances, nil
}

// Run executes query testing for all test files
func (qt *QueryTester) Run() error {
	if err := qt.validateTokens(); err != nil {
		return err
	}
	if err := qt.validateContactPoints(); err != nil {
		return err
	}
	fmt.Println("Testing queries against the datasource")
	queryTestResults := make(map[string][]model.QueryTestResult, len(qt.testFiles))

	for _, inputFile := range qt.testFiles {
		fmt.Printf("Testing queries for file: %s\n", inputFile)
		conversionContent, err := shared.ReadLocalFile(inputFile)
		if err != nil {
			fmt.Printf("Error reading file %s: %v\n", inputFile, err)
			if !shared.GetConfigBool(nil, qt.config.Defaults.Integration.ContinueOnQueryTestingErrors) {
				return err
			}
			continue
		}

		var conversionObject model.ConversionOutput
		err = json.Unmarshal([]byte(conversionContent), &conversionObject)
		if err != nil {
			fmt.Printf("Error unmarshalling conversion output for file %s: %v\n", inputFile, err)
			if !shared.GetConfigBool(nil, qt.config.Defaults.Integration.ContinueOnQueryTestingErrors) {
				return fmt.Errorf("error unmarshalling conversion output: %v", err)
			}
			continue
		}

		// Find matching configuration using ConversionName
		var cfg model.NamedConfigBlock
		for _, c := range qt.config.Configurations {
			if c.Name == conversionObject.ConversionName {
				cfg = c
				break
			}
		}
		if cfg.Name == "" {
			fmt.Printf("Warning: No configuration found for conversion name: %s, skipping file: %s\n", conversionObject.ConversionName, inputFile)
			continue
		}

		// Skip if TestQueries is not enabled for this configuration (its own setting, else the default)
		if !shared.GetConfigBool(cfg.Integration.TestQueries, qt.config.Defaults.Integration.TestQueries) {
			continue
		}

		// Per-configuration ContinueOnQueryTestingErrors overrides the default
		continueOnQueryTestingErrors := shared.GetConfigBool(cfg.Integration.ContinueOnQueryTestingErrors, qt.config.Defaults.Integration.ContinueOnQueryTestingErrors)

		queries := conversionObject.Queries
		if len(queries) == 0 {
			fmt.Printf("No queries found in conversion object for file %s\n", inputFile)
			continue
		}

		// Check instances only for conversions with queries in this run.
		if _, err := resolveQueryInstances(cfg, qt.config.Defaults); err != nil {
			return err
		}

		// Convert queries slice to map with refIDs
		queryMap := make(map[string]string, len(queries))
		for index, query := range queries {
			refID := fmt.Sprintf("A%d", index)
			queryMap[refID] = query
		}

		// Test all queries against the datasource
		queryResults, err := qt.TestQueries(
			queryMap, cfg, qt.config.Defaults, continueOnQueryTestingErrors,
		)
		if err != nil {
			fmt.Printf("Error testing queries for file %s: %v\n", inputFile, err)
			// Return error if continue on query testing errors is not enabled
			if !continueOnQueryTestingErrors {
				return err
			}
		}

		for _, result := range queryResults {
			if len(result.Stats.Errors) > 0 {
				fmt.Printf("Query testing errors occurred for file %s\n", inputFile)
				fmt.Printf("Datasource: %s\n", result.Datasource)
				for _, error := range result.Stats.Errors {
					fmt.Printf("Error: %s\n", error)
				}
			}
		}

		if len(queryResults) > 0 {
			fmt.Printf("Query testing completed successfully for file %s\n", inputFile)
			if len(queryResults) == 1 {
				result := queryResults[0]
				fmt.Printf("Query returned results: %d\n", result.Stats.Count)
				if result.Stats.ExecutionTime.Unit != "" {
					fmt.Printf("Execution time: %g %s\n", result.Stats.ExecutionTime.Value, result.Stats.ExecutionTime.Unit)
				}
				if result.Stats.BytesProcessed.Unit != "" {
					fmt.Printf("Bytes processed: %g %s\n", result.Stats.BytesProcessed.Value, result.Stats.BytesProcessed.Unit)
				}
			} else {
				fmt.Printf("Queries returned results:\n")
				for i, result := range queryResults {
					fmt.Printf("Query %d: %d\n", i, result.Stats.Count)
					if result.Stats.ExecutionTime.Unit != "" {
						fmt.Printf("  Execution time: %g %s\n", result.Stats.ExecutionTime.Value, result.Stats.ExecutionTime.Unit)
					}
					if result.Stats.BytesProcessed.Unit != "" {
						fmt.Printf("  Bytes processed: %g %s\n", result.Stats.BytesProcessed.Value, result.Stats.BytesProcessed.Unit)
					}
				}
			}
		} else if err == nil {
			fmt.Printf("Query testing completed successfully for file %s\n", inputFile)
		}

		queryTestResults[inputFile] = queryResults
	}

	resultsJSON, err := json.Marshal(queryTestResults)
	if err != nil {
		return fmt.Errorf("error marshalling query results: %v", err)
	}

	// Write to a file rather than $GITHUB_OUTPUT directly, since this blob can grow large enough to hit E2BIG.
	resultsPath := os.Getenv("TEST_QUERY_RESULTS_FILE")
	if resultsPath == "" {
		resultsPath = "test-query-results.json"
	}
	if err := shared.SetFileOutput("test_query_results_file", resultsPath, string(resultsJSON)); err != nil {
		return fmt.Errorf("failed to write test query results file: %w", err)
	}

	return nil
}

// TestQueries tests a map of queries against the datasource
func (qt *QueryTester) TestQueries(queries map[string]string, cfg model.NamedConfigBlock, defaults model.ConfigBlock, continueOnQueryTestingErrors bool) ([]model.QueryTestResult, error) {
	queryResults := make([]model.QueryTestResult, 0, len(queries))
	datasource := shared.GetConfigValue(cfg.Integration.DataSource, defaults.Integration.DataSource, "")
	// Determine datasource type using the same logic as createAlertQuery
	datasourceType := shared.GetConfigValue(
		cfg.Integration.DataSourceType,
		defaults.Integration.DataSourceType,
		shared.GetConfigValue(cfg.Conversion.Target, defaults.Conversion.Target, shared.Loki),
	)
	customModel := shared.GetConfigValue(cfg.Integration.QueryModel, defaults.Integration.QueryModel, "")
	from := shared.GetConfigValue(cfg.Integration.From, defaults.Integration.From, "now-1h")
	to := shared.GetConfigValue(cfg.Integration.To, defaults.Integration.To, "now")
	grafanaInstances, err := resolveQueryInstances(cfg, defaults)
	if err != nil {
		return nil, err
	}
	tokens, err := shared.ParseGrafanaTokens(os.Getenv("INTEGRATOR_GRAFANA_SA_TOKEN"))
	if err != nil {
		return nil, fmt.Errorf("invalid Grafana SA token: %w", err)
	}
	// Every instance needs its own token before any query is tested against any of them
	instanceTokens := make(map[string]string, len(grafanaInstances))
	for _, grafanaInstance := range grafanaInstances {
		token, err := tokens.For(grafanaInstance)
		if err != nil {
			return nil, fmt.Errorf("configuration %q: %w", cfg.Name, err)
		}
		instanceTokens[grafanaInstance] = token
	}
	timeout := shared.ParseDurationOrDefault(cfg.Deployment.Timeout, qt.timeout)
	showSampleValues := shared.GetConfigBool(cfg.Integration.ShowSampleValues, defaults.Integration.ShowSampleValues)
	showLogLines := shared.GetConfigBool(cfg.Integration.ShowLogLines, defaults.Integration.ShowLogLines)

	// Sort refIDs to ensure consistent ordering
	refIDs := make([]string, 0, len(queries))
	for refID := range queries {
		refIDs = append(refIDs, refID)
	}
	sort.Strings(refIDs)

	for _, refID := range refIDs {
		query := queries[refID]
		for _, grafanaInstance := range grafanaInstances {
			// Generate explore link first so it's available even if query testing fails
			// (e.g., auth failure) — the link is a pure deeplink and doesn't depend on
			// the test response.
			orgID := shared.GetConfigValueInt64(cfg.Integration.OrgID, defaults.Integration.OrgID)
			exploreLink, err := GenerateExploreLink(
				query, datasource, datasourceType, cfg, defaults,
				grafanaInstance,
				from,
				to,
				orgID,
			)
			if err != nil {
				return nil, fmt.Errorf("error generating explore link: %v", err)
			}

			// A Loki metric query returns no frames when it matches nothing, and the execution time and
			// bytes processed are only reported in a frame's metadata. Padding the query we test (but not
			// the one in the Explore link) keeps them, without running the query a second time.
			testQuery := query
			paddedQuery := customModel == "" && datasourceType == shared.Loki && integrate.IsLokiMetricQuery(query)
			if paddedQuery {
				testQuery = integrate.PadLokiMetricQuery(query)
			}

			resp, err := integrate.TestQuery(
				testQuery,
				datasource,
				grafanaInstance,
				instanceTokens[grafanaInstance],
				refID,
				from,
				to,
				customModel,
				timeout,
			)
			if err != nil {
				queryResults = append(queryResults, model.QueryTestResult{
					Datasource: datasource,
					Link:       exploreLink,
					Stats: model.Stats{
						Fields: make(map[string]string),
						Errors: []string{err.Error()},
					},
				})
				if !continueOnQueryTestingErrors {
					return queryResults, fmt.Errorf("error testing query %s: %v", query, err)
				}
				continue
			}
			// Parse the response to extract statistics
			result := model.QueryTestResult{
				Datasource: datasource,
				Link:       exploreLink,
				Stats: model.Stats{
					Fields: make(map[string]string),
					Errors: make([]string, 0),
				},
			}

			// Parse the response to extract statistics
			var responseData model.QueryResponse
			if err := json.Unmarshal(resp, &responseData); err != nil {
				result.Stats.Errors = append(result.Stats.Errors, fmt.Sprintf("error unmarshalling query response: %v", err))
				queryResults = append(queryResults, result)
				if !continueOnQueryTestingErrors {
					return queryResults, fmt.Errorf("error unmarshalling query response: %v", err)
				}
				continue
			}

			// Process errors
			for _, err := range responseData.Errors {
				if err.Type != "cancelled" && err.Message != "" {
					result.Stats.Errors = append(result.Stats.Errors, err.Message)
				}
			}

			// Process data frames from all results
			var frameErr error
			for _, resultFrame := range responseData.Results {
				for _, frame := range resultFrame.Frames {
					if err := ProcessFrame(
						frame,
						&result,
						showSampleValues,
						showLogLines,
						paddedQuery,
					); err != nil {
						frameErr = err
						break
					}
				}
				if frameErr != nil {
					break
				}
			}

			if frameErr != nil {
				result.Stats.Errors = append(result.Stats.Errors, fmt.Sprintf("error processing frame: %v", frameErr))
				queryResults = append(queryResults, result)
				if !continueOnQueryTestingErrors {
					return queryResults, fmt.Errorf("error processing frame: %v", frameErr)
				}
				continue
			}

			queryResults = append(queryResults, result)
			// Grafana currently returns HTTP 400 for query errors (handled in integrate.TestQuery).
			// Guard against a 200 response with top-level errors in case that behaviour ever changes.
			if !continueOnQueryTestingErrors && len(result.Stats.Errors) > 0 {
				return queryResults, fmt.Errorf("error testing query %s: %s", query, strings.Join(result.Stats.Errors, "; "))
			}
		}
	}

	return queryResults, nil
}

var (
	bytesProcessedStatKey = "Summary: total bytes processed"
	executionTimeStatKey  = "Summary: exec time"
)

// siByteUnits are the SI (decimal) prefixes, in steps of 1000, as Grafana displays them
var siByteUnits = []string{"B", "kB", "MB", "GB", "TB", "PB", "EB"}

// toSIBytes scales a byte count reported in Grafana's "decbytes" unit (bytes(SI)) to the largest
// SI unit (kB, MB, ...) in which the value is at least 1, rounded to two decimal places, matching
// how Grafana itself displays the value. Other units are returned unchanged.
func toSIBytes(value float64, unit string) model.MetricValue {
	if unit != "decbytes" {
		return model.MetricValue{Value: value, Unit: unit}
	}
	idx := 0
	for math.Abs(value) >= 1000 && idx < len(siByteUnits)-1 {
		value /= 1000
		idx++
	}
	if idx > 0 {
		value = math.Round(value*100) / 100
	}
	return model.MetricValue{Value: value, Unit: siByteUnits[idx]}
}

// ProcessFrame processes a single frame from the query response and updates the result stats.
// When ignoreZeroValues is set, rows whose "Value" is zero are not counted: they are the padding
// added to a metric query so that its statistics are reported, not results.
func ProcessFrame(frame model.Frame, result *model.QueryTestResult, showSampleValues, showLogLines, ignoreZeroValues bool) error {
	// Get metrics from frame metadata (Stats are nested within Schema.Meta)
	for _, stat := range frame.Schema.Meta.Stats {
		switch {
		case strings.Contains(stat.DisplayName, bytesProcessedStatKey):
			result.Stats.BytesProcessed = toSIBytes(stat.Value, stat.Unit)
		case strings.Contains(stat.DisplayName, executionTimeStatKey):
			result.Stats.ExecutionTime = model.MetricValue{
				Value: stat.Value,
				Unit:  stat.Unit,
			}
		}
	}

	// Map field names to their indices
	fieldIndices := make(map[string]int)
	for i, field := range frame.Schema.Fields {
		fieldIndices[field.Name] = i
	}

	// Determine which field holds the log line: "Line" (legacy) or "body" (newer)
	var lineLabel string
	var lineIndex int
	if idx, ok := fieldIndices["Line"]; ok {
		lineLabel, lineIndex = "Line", idx
	} else if idx, ok := fieldIndices["body"]; ok {
		lineLabel, lineIndex = "body", idx
	}

	if showLogLines && lineLabel == "" {
		return fmt.Errorf("cannot show log lines: frame has neither a %q nor a %q field", "Line", "body")
	}

	// Skip if no values
	if len(frame.Data.Values) == 0 {
		return nil
	}

	// Get the number of rows from the first field's values
	numRows := 0
	for _, values := range frame.Data.Values {
		if len(values) > numRows {
			numRows = len(values)
		}
	}
	countedRows := numRows
	if ignoreZeroValues {
		if valueIndex, ok := fieldIndices["Value"]; ok && valueIndex < len(frame.Data.Values) {
			countedRows = countNonZero(frame.Data.Values[valueIndex])
		}
	}
	result.Stats.Count += countedRows

	// Process each row of values
	for rowIndex := 0; rowIndex < numRows; rowIndex++ {
		// Process labels if present
		if labelIndex, ok := fieldIndices["labels"]; ok {
			if labelIndex < len(frame.Data.Values) {
				if rowIndex < len(frame.Data.Values[labelIndex]) {
					if labelValues, ok := frame.Data.Values[labelIndex][rowIndex].(map[string]any); ok {
						for label, value := range labelValues {
							if _, exists := result.Stats.Fields[label]; !exists {
								if showSampleValues {
									result.Stats.Fields[label] = fmt.Sprintf("%v", value)
								} else {
									result.Stats.Fields[label] = ""
								}
							}
						}
					}
				}
			}
		}

		// Process the log line, if requested and present
		if showLogLines && lineIndex < len(frame.Data.Values) && rowIndex < len(frame.Data.Values[lineIndex]) {
			if lineValue, ok := frame.Data.Values[lineIndex][rowIndex].(string); ok {
				if _, exists := result.Stats.Fields[lineLabel]; !exists {
					result.Stats.Fields[lineLabel] = lineValue
				}
			}
		}
	}
	return nil
}

// countNonZero counts the values that aren't a numeric zero
func countNonZero(values []any) int {
	count := 0
	for _, value := range values {
		if number, ok := value.(float64); ok && number == 0 {
			continue
		}
		count++
	}
	return count
}
