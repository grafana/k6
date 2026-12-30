package summary

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"go.k6.io/k6/v2/internal/lib/summary"
	"go.k6.io/k6/v2/metrics"
)

func Test_extractPercentileThresholdSource(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		source          string
		expAgg          string
		expPercentile   float64
		expIsPercentile bool
	}{
		"empty source": {
			source: "", expAgg: "", expPercentile: 0, expIsPercentile: false,
		},
		"invalid source": {
			source: "rate<<<<0.01", expAgg: "", expPercentile: 0, expIsPercentile: false,
		},
		"rate threshold": {
			source: "rate<0.01", expAgg: "", expPercentile: 0, expIsPercentile: false,
		},
		"integer percentile": {
			source: "p(95)<200", expAgg: "p(95)", expPercentile: 95, expIsPercentile: true,
		},
		"floating-point percentile": {
			source: "p(99.9)<=200", expAgg: "p(99.9)", expPercentile: 99.9, expIsPercentile: true,
		},
		"percentile with whitespaces": {
			source: "  p(99.9)  <  200  ", expAgg: "p(99.9)", expPercentile: 99.9, expIsPercentile: true,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			agg, percentile, isPercentile := extractPercentileThresholdSource(tc.source)
			assert.Equal(t, tc.expAgg, agg)
			assert.Equal(t, tc.expPercentile, percentile)
			assert.Equal(t, tc.expIsPercentile, isPercentile)
		})
	}
}

func Test_populateSummaryGroup_metricSections(t *testing.T) {
	t.Parallel()

	// The section each metric is expected in, empty when the mode hides it.
	tests := map[string]struct {
		compact, full string
	}{
		// Custom metrics whose name starts like a built-in one.
		"checks_by_region":    {compact: "custom", full: "custom"},
		"checksum_errors":     {compact: "custom", full: "custom"},
		"group_duration_max":  {compact: "custom", full: "custom"},
		"http_req_waiting_eu": {compact: "custom", full: "custom"},
		"http_reqs_cached":    {compact: "custom", full: "custom"},
		"iterations_failed":   {compact: "custom", full: "custom"},
		"vus_logged_in":       {compact: "custom", full: "custom"},
		"data_sent_total":     {compact: "custom", full: "custom"},

		"checks_by_region{region:eu}": {compact: "custom", full: "custom"},

		// Built-in metrics and their sub-metrics.
		"checks":                                    {},
		"checks{group:::auth}":                      {},
		"group_duration":                            {},
		"group_duration{group:::auth}":              {},
		"http_req_waiting":                          {full: "http"},
		"http_req_waiting{status:200}":              {full: "http"},
		"http_req_duration":                         {compact: "http", full: "http"},
		"http_req_duration{expected_response:true}": {compact: "http", full: "http"},
		"iterations":                                {compact: "execution", full: "execution"},
		"iterations{scenario:login}":                {compact: "execution", full: "execution"},
		"vus_max":                                   {compact: "execution", full: "execution"},
		"data_sent":                                 {compact: "network", full: "network"},
		"data_sent{scenario:login}":                 {compact: "network", full: "network"},
	}

	sectionOf := func(m summary.Metrics, name string) string {
		for section, sectionMetrics := range map[string]map[string]summary.Metric{
			"http": m.HTTP, "execution": m.Execution, "network": m.Network, "custom": m.Custom,
		} {
			if _, ok := sectionMetrics[name]; ok {
				return section
			}
		}
		return ""
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// A rate, because that is the type checks are expected to have.
			metric := &metrics.Metric{Name: name, Type: metrics.Rate, Sink: metrics.NewSink(metrics.Rate)}
			data := newAggregatedGroupData()
			data.aggregatedMetrics[name] = relayAggregatedMetricFrom(metric)
			data.groupDataFor("auth").aggregatedMetrics[name] = relayAggregatedMetricFrom(metric)

			for mode, expected := range map[summary.Mode]string{
				summary.ModeCompact: tc.compact,
				summary.ModeFull:    tc.full,
			} {
				group := summary.NewGroup()
				populateSummaryGroup(mode, &group, data, time.Second, nil)

				assert.Equal(t, expected, sectionOf(group.Metrics, name), "%s mode", mode)
				assert.Equal(t, expected, sectionOf(group.Groups["auth"].Metrics, name), "%s mode, in a group", mode)
			}
		})
	}
}
