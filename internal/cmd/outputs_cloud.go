package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mstoykov/envconfig"
	"github.com/sirupsen/logrus"
	"gopkg.in/guregu/null.v3"

	"go.k6.io/k6/v2/cloudapi"
	"go.k6.io/k6/v2/cmd/state"
	"go.k6.io/k6/v2/internal/build"
	"go.k6.io/k6/v2/internal/cloudapi/provisioning"
	cloudlog "go.k6.io/k6/v2/internal/log/cloud"
	cloudsecrets "go.k6.io/k6/v2/internal/secretsource/cloud"
	"go.k6.io/k6/v2/lib"
	"go.k6.io/k6/v2/lib/types"
	"go.k6.io/k6/v2/metrics"
)

const (
	defaultTestName = "k6 test"
	testRunIDKey    = "K6_CLOUDRUN_TEST_RUN_ID"
)

// createCloudTest performs test and Cloud configuration validations and prepares the test run.
// It creates a new test run in the k6 Cloud backend unless a PushRefID is provided,
// in which case it reuses an existing test run.
//
// This method also sets the test run ID in the environment so it can be used later,
// and applies any Cloud configuration overrides returned by the API.
//
//nolint:funlen
func createCloudTest(gs *state.GlobalState, test *loadedAndConfiguredTest) error {
	// Otherwise, we continue normally with the creation of the test run in the k6 Cloud backend services.
	conf, warn, err := cloudapi.GetConsolidatedConfig(
		test.derivedConfig.Collectors[builtinOutputCloud.String()],
		gs.Env,
		"", // Historically used for -o cloud=..., no longer used (deprecated).
		test.derivedConfig.Cloud,
	)
	if err != nil {
		return err
	}

	if warn != "" {
		gs.Logger.Warn(warn)
	}

	if err := checkCloudLogin(conf); err != nil {
		return err
	}

	// If not, we continue with some validations and the creation of the test run.
	if err := validateRequiredSystemTags(test.derivedConfig.SystemTags); err != nil {
		return err
	}

	if conf.Name, err = resolveCloudTestName(conf.Name, test.source.URL.String()); err != nil {
		return err
	}

	thresholds := make(map[string][]string)
	for name, t := range test.derivedConfig.Thresholds {
		for _, threshold := range t.Thresholds {
			thresholds[name] = append(thresholds[name], threshold.Source)
		}
	}

	et, err := lib.NewExecutionTuple(
		test.derivedConfig.ExecutionSegment,
		test.derivedConfig.ExecutionSegmentSequence,
	)
	if err != nil {
		return err
	}
	executionPlan := test.derivedConfig.Scenarios.GetFullExecutionRequirements(et)

	duration, testEnds := lib.GetEndOffset(executionPlan)
	if !testEnds {
		return errors.New("tests with unspecified duration are not allowed when outputting data to k6 cloud")
	}

	if conf.MetricPushConcurrency.Int64 < 1 {
		return fmt.Errorf("metrics push concurrency must be a positive number but is %d",
			conf.MetricPushConcurrency.Int64)
	}

	if conf.MaxTimeSeriesInBatch.Int64 < 1 {
		return fmt.Errorf("max allowed number of time series in a single batch must be a positive number but is %d",
			conf.MaxTimeSeriesInBatch.Int64)
	}

	if conf.PushRefID.Valid && conf.PushRefID.String != "" {
		if err := applyExternalProvisioningCreds(gs, test, &conf); err != nil {
			return err
		}
		test.preInitState.RuntimeOptions.Env[testRunIDKey] = conf.PushRefID.String
		gs.Logger.Debug("using PushRefID, skipping CreateTestRun")
		// Externally-provisioned run: the run id is the PushRefID.
		configureCloudLogPusher(gs, conf, conf.PushRefID.String)
		return nil
	}

	var testArchive *lib.Archive
	if !test.derivedConfig.NoArchiveUpload.Bool {
		testArchive = test.makeArchive()
		// The runner only has the script options at this point, so include the CLI/env/config ones.
		testArchive.Options = test.consolidatedConfig.Options
	}

	logger := gs.Logger.WithFields(logrus.Fields{"output": builtinOutputCloud.String()})

	// The stack ID is required (checkCloudLogin enforces it) and passed as
	// int64; provisioning.NewClient handles the int32 boundary internally.
	provClient, err := provisioning.NewClient(
		logger, conf.Token.String, conf.Hostv6.String, build.Version,
		conf.StackID.Int64,
		conf.Timeout.TimeDuration(),
	)
	if err != nil {
		return err
	}

	if conf.ProjectID.Int64 == 0 {
		projectID, err := resolveDefaultProjectID(gs, &conf)
		if err != nil {
			return err
		}
		if projectID > 0 {
			conf.ProjectID = null.IntFrom(projectID)
		}
	}

	// Marshal the resolved lib.Options as json.RawMessage for the request
	// body's `options` field. No map[string]any round-trip — preserves
	// typed precision from lib.Options custom marshalers.
	optionsJSON, err := json.Marshal(test.derivedConfig.Options)
	if err != nil {
		return fmt.Errorf("marshalling options: %w", err)
	}

	ctx := gs.Ctx
	result, err := provClient.ProvisionLocalExecution(ctx, provisioning.ProvisionParams{
		Name:          conf.Name.String,
		ProjectID:     conf.ProjectID.Int64,
		MaxVUs:        int64(lib.GetMaxPossibleVUs(executionPlan)), //nolint:gosec
		TotalDuration: int64(duration / time.Second),
		Options:       json.RawMessage(optionsJSON),
		Archive:       testArchive,
	})
	if err != nil {
		return err
	}

	// Stash testRunID in env (existing pattern).
	test.preInitState.RuntimeOptions.Env[testRunIDKey] = strconv.FormatInt(result.TestRunID, 10)

	// Apply runtime_config metrics tuning to the Config. Malformed duration
	// strings from the backend are logged as warnings, not failures.
	conf = conf.Apply(buildConfigFromRuntimeConfig(logger, result.RuntimeConfig))

	// Set the Config fields that the cloud Output reads for metrics push.
	conf.MetricsPushURL = null.StringFrom(result.RuntimeConfig.Metrics.PushURL)
	conf.TestRunToken = null.StringFrom(result.RuntimeConfig.TestRunToken)

	// Set the test run details page URL for the output banner.
	conf.TestRunDetails = null.StringFrom(result.TestRunDetailsPageURL)

	// Register secrets config (always present in the provisioning response).
	if gs.CloudSecretSource != nil {
		gs.CloudSecretSource.SetConfig(&cloudsecrets.Config{
			Token:        result.RuntimeConfig.TestRunToken,
			Endpoint:     result.RuntimeConfig.Secrets.Endpoint,
			ResponsePath: result.RuntimeConfig.Secrets.ResponsePath,
		})
	}

	// Configure the log pusher for the self-provisioned run. The run id is
	// the provisioning result's TestRunID.
	configureCloudLogPusher(gs, conf, strconv.FormatInt(result.TestRunID, 10))

	// Serialise overridden Config back into the collectors map (existing pattern).
	raw, err := cloudConfToRawMessage(conf)
	if err != nil {
		return fmt.Errorf("could not serialize overridden cloud configuration: %w", err)
	}
	if test.derivedConfig.Collectors == nil {
		test.derivedConfig.Collectors = make(map[string]json.RawMessage)
	}
	test.derivedConfig.Collectors[builtinOutputCloud.String()] = raw

	return nil
}

// applyExternalProvisioningCreds handles the externally-provisioned
// `--local-execution` flow, signalled by K6_CLOUD_PUSH_REF_ID: an external
// service created and started the run and hands its scoped push credentials
// to this local k6 via env. It reads K6_CLOUD_METRICS_PUSH_URL and
// K6_CLOUD_TEST_RUN_TOKEN explicitly here — they are deliberately NOT
// env-bound on cloudapi.Config, so a stray env var can never override the
// values the self-provision flow obtains from the provisioning response.
// It requires both-or-neither and, when both are present, sets them on conf
// (so downstream consumers such as the log pusher see them) and bakes them
// into the serialized cloud config that the Output reads. It also reads the
// K6_CLOUD_LOGS_* log-push config, which the external flow supplies the same
// way.
func applyExternalProvisioningCreds(
	gs *state.GlobalState, test *loadedAndConfiguredTest, conf *cloudapi.Config,
) error {
	// The log-push config is env-supplied for an external run and likewise not
	// env-bound on the Config, so read it explicitly here (before the checks
	// below, which require the token when a logs URL is set).
	if err := applyExternalLogsConfig(gs, conf); err != nil {
		return err
	}
	pushURL := gs.Env["K6_CLOUD_METRICS_PUSH_URL"]
	token := gs.Env["K6_CLOUD_TEST_RUN_TOKEN"]
	if (pushURL == "") != (token == "") {
		return errors.New("both K6_CLOUD_METRICS_PUSH_URL and " +
			"K6_CLOUD_TEST_RUN_TOKEN must be set together")
	}
	// A logs push URL is authenticated with the same scoped token, so reject a
	// logs URL supplied without it rather than silently streaming nothing.
	if token == "" && conf.LogsPushURL.Valid && conf.LogsPushURL.String != "" {
		return errors.New("K6_CLOUD_LOGS_PUSH_URL requires K6_CLOUD_TEST_RUN_TOKEN")
	}
	if pushURL == "" {
		return nil
	}

	conf.MetricsPushURL = null.StringFrom(pushURL)
	conf.TestRunToken = null.StringFrom(token)
	raw, err := cloudConfToRawMessage(*conf)
	if err != nil {
		return fmt.Errorf("could not serialize cloud configuration: %w", err)
	}
	if test.derivedConfig.Collectors == nil {
		test.derivedConfig.Collectors = make(map[string]json.RawMessage)
	}
	test.derivedConfig.Collectors[builtinOutputCloud.String()] = raw
	return nil
}

// externalLogsConfig mirrors the K6_CLOUD_LOGS_* env vars an external
// orchestrator uses to hand the log-push settings to a local k6. These are
// read explicitly (the Logs* fields are not env-bound on cloudapi.Config) so a
// stray env value can't override the run-scoped logs config in the
// self-provisioned flow.
type externalLogsConfig struct {
	PushURL       null.String        `envconfig:"K6_CLOUD_LOGS_PUSH_URL"`
	Level         null.String        `envconfig:"K6_CLOUD_LOGS_LEVEL"`
	Limit         null.Int           `envconfig:"K6_CLOUD_LOGS_LIMIT"`
	PushPeriod    types.NullDuration `envconfig:"K6_CLOUD_LOGS_PUSH_PERIOD"`
	MsgMaxSize    null.Int           `envconfig:"K6_CLOUD_LOGS_MESSAGE_MAX_SIZE"`
	AllowedLabels []string           `envconfig:"K6_CLOUD_LOGS_ALLOWED_LABELS"`
}

// applyExternalLogsConfig reads the K6_CLOUD_LOGS_* env vars into conf for the
// externally-provisioned flow, where there is no provisioning response to
// supply them. It uses the same envconfig parsing as GetConsolidatedConfig, so
// malformed values fail the same way.
func applyExternalLogsConfig(gs *state.GlobalState, conf *cloudapi.Config) error {
	var elc externalLogsConfig
	if err := envconfig.Process("", &elc, func(key string) (string, bool) {
		v, ok := gs.Env[key]
		return v, ok
	}); err != nil {
		return err
	}
	conf.LogsPushURL = elc.PushURL
	conf.LogsLevel = elc.Level
	conf.LogsLimit = elc.Limit
	conf.LogsPushPeriod = elc.PushPeriod
	conf.LogsMessageMaxSize = elc.MsgMaxSize
	conf.LogsAllowedLabels = elc.AllowedLabels
	return nil
}

// validateRequiredSystemTags checks if all required tags are present.
func validateRequiredSystemTags(scriptTags *metrics.SystemTagSet) error {
	var missingRequiredTags []string
	requiredTags := metrics.SystemTagSet(metrics.TagName |
		metrics.TagMethod |
		metrics.TagStatus |
		metrics.TagError |
		metrics.TagCheck |
		metrics.TagGroup)
	for _, tag := range metrics.SystemTagValues() {
		if requiredTags.Has(tag) && !scriptTags.Has(tag) {
			missingRequiredTags = append(missingRequiredTags, tag.String())
		}
	}
	if len(missingRequiredTags) > 0 {
		return fmt.Errorf(
			"the cloud output needs the following system tags enabled: %s",
			strings.Join(missingRequiredTags, ", "),
		)
	}
	return nil
}

func cloudConfToRawMessage(conf cloudapi.Config) (json.RawMessage, error) {
	var buff bytes.Buffer
	enc := json.NewEncoder(&buff)
	if err := enc.Encode(conf); err != nil {
		return nil, err
	}
	return buff.Bytes(), nil
}

// resolveCloudTestName returns the test name from the config, or derives it from
// the script path when the config name is unset. A name of "-" is replaced
// with the default test name.
func resolveCloudTestName(name null.String, scriptPath string) (null.String, error) {
	if !name.Valid || name.String == "" {
		if scriptPath == "" {
			return name, errors.New("script name not set, please specify K6_CLOUD_NAME or options.cloud.name")
		}
		name = null.StringFrom(filepath.Base(scriptPath))
	}
	if name.String == "-" {
		name = null.StringFrom(defaultTestName)
	}
	return name, nil
}

// buildConfigFromRuntimeConfig maps provisioning RuntimeConfig fields
// to cloudapi.Config fields.
//
// If the backend returns an unparseable duration string, a warning is
// logged and the cloudapi.Config default is kept. Graceful degradation
// is preferable to blocking the user for a backend-side bug.
func buildConfigFromRuntimeConfig(
	logger logrus.FieldLogger, rc provisioning.RuntimeConfig,
) cloudapi.Config {
	cfg := cloudapi.Config{}

	// metrics.push_interval (string nullable) → MetricPushInterval (NullDuration)
	if v := rc.Metrics.PushInterval; v != nil {
		if d, err := time.ParseDuration(*v); err == nil {
			cfg.MetricPushInterval = types.NewNullDuration(d, true)
		} else {
			logger.WithError(err).WithField("field", "push_interval").
				Warn("invalid duration in runtime_config; using default")
		}
	}
	// metrics.push_concurrency (int32 nullable) → MetricPushConcurrency (null.Int)
	if v := rc.Metrics.PushConcurrency; v != nil {
		cfg.MetricPushConcurrency = null.IntFrom(int64(*v))
	}
	// metrics.aggregation_period (string nullable) → AggregationPeriod (NullDuration)
	if v := rc.Metrics.AggregationPeriod; v != nil {
		if d, err := time.ParseDuration(*v); err == nil {
			cfg.AggregationPeriod = types.NewNullDuration(d, true)
		} else {
			logger.WithError(err).WithField("field", "aggregation_period").
				Warn("invalid duration in runtime_config; using default")
		}
	}
	// metrics.aggregation_wait_period (string nullable) → AggregationWaitPeriod
	if v := rc.Metrics.AggregationWaitPeriod; v != nil {
		if d, err := time.ParseDuration(*v); err == nil {
			cfg.AggregationWaitPeriod = types.NewNullDuration(d, true)
		} else {
			logger.WithError(err).WithField("field", "aggregation_wait_period").
				Warn("invalid duration in runtime_config; using default")
		}
	}
	// metrics.max_samples_per_package (int32 nullable) → MaxTimeSeriesInBatch
	// (semantically the same field — per-batch series cap)
	if v := rc.Metrics.MaxSamplesPerPackage; v != nil {
		cfg.MaxTimeSeriesInBatch = null.IntFrom(int64(*v))
	}

	// rc.Metrics.AggregationMinSamples is intentionally not mapped.
	// expv2 has no min-samples aggregation knob; adding one would
	// require changes to output/cloud/expv2/{collect.go, flush.go}.

	// logs.push_url (string) → LogsPushURL
	if v := rc.Logs.PushURL; v != "" {
		cfg.LogsPushURL = null.StringFrom(v)
	}
	// logs.level (string) → LogsLevel
	if v := rc.Logs.Level; v != "" {
		cfg.LogsLevel = null.StringFrom(v)
	}
	// logs.limit (int32) → LogsLimit
	if v := rc.Logs.Limit; v != 0 {
		cfg.LogsLimit = null.IntFrom(int64(v))
	}
	// logs.push_period_seconds (string) → LogsPushPeriod (NullDuration)
	if v := rc.Logs.PushPeriodSeconds; v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.LogsPushPeriod = types.NewNullDuration(d, true)
		} else {
			logger.WithError(err).WithField("field", "push_period_seconds").
				Warn("invalid duration in runtime_config; using default")
		}
	}
	// logs.message_max_size (int32) → LogsMessageMaxSize
	if v := rc.Logs.MessageMaxSize; v != 0 {
		cfg.LogsMessageMaxSize = null.IntFrom(int64(v))
	}
	// logs.allowed_labels ([]string) → LogsAllowedLabels
	if v := rc.Logs.AllowedLabels; len(v) > 0 {
		cfg.LogsAllowedLabels = v
	}

	return cfg
}

// configureCloudLogPusher points the registered cloud log pusher at the
// run. It is a no-op unless the pusher was registered (i.e.
// --local-execution without --no-cloud-logs).
func configureCloudLogPusher(gs *state.GlobalState, conf cloudapi.Config, testRunID string) {
	if gs.CloudLogPusher == nil {
		return
	}
	gs.CloudLogPusher.SetConfig(logPusherConfig(conf, testRunID))
}

// logPusherConfig translates the resolved cloudapi.Config log-push fields
// into the cloud log pusher's config. testRunID is the run identifier used
// as the required test_run_id stream label: result.TestRunID in the
// self-provisioned flow, PushRefID in the externally-provisioned flow.
func logPusherConfig(conf cloudapi.Config, testRunID string) cloudlog.Config {
	return cloudlog.Config{
		PushURL:       conf.LogsPushURL.String,
		Token:         conf.TestRunToken.String,
		TestRunID:     testRunID,
		Level:         conf.LogsLevel.String,
		Limit:         int(conf.LogsLimit.Int64),
		PushPeriod:    conf.LogsPushPeriod.TimeDuration(),
		MsgMaxSize:    int(conf.LogsMessageMaxSize.Int64),
		AllowedLabels: conf.LogsAllowedLabels,
	}
}
