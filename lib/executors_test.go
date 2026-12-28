package lib

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// executionRequirementsConfig only implements the methods needed to combine execution steps.
type executionRequirementsConfig struct {
	ExecutorConfig
	name      string
	startTime time.Duration
	steps     []ExecutionStep
}

func (c executionRequirementsConfig) GetName() string { return c.name }

func (c executionRequirementsConfig) GetStartTime() time.Duration { return c.startTime }

func (c executionRequirementsConfig) GetExecutionRequirements(*ExecutionTuple) []ExecutionStep {
	return c.steps
}

func TestGetFullExecutionRequirements(t *testing.T) {
	t.Parallel()

	configs := ScenarioConfigs{
		"b": executionRequirementsConfig{
			name: "b",
			steps: []ExecutionStep{
				{TimeOffset: 0, PlannedVUs: 2, MaxUnplannedVUs: 3},
				{TimeOffset: time.Second, PlannedVUs: 4, MaxUnplannedVUs: 1},
				{TimeOffset: time.Second, PlannedVUs: 1, MaxUnplannedVUs: 1},
				{TimeOffset: 2 * time.Second},
			},
		},
		"a": executionRequirementsConfig{
			name: "a",
			steps: []ExecutionStep{
				{TimeOffset: 0, PlannedVUs: 3, MaxUnplannedVUs: 2},
				{TimeOffset: time.Second, PlannedVUs: 3, MaxUnplannedVUs: 2},
				{TimeOffset: time.Second, MaxUnplannedVUs: 5},
				{TimeOffset: 2 * time.Second},
			},
		},
		"c": executionRequirementsConfig{
			name: "c", startTime: time.Second,
			steps: []ExecutionStep{
				{TimeOffset: 0, PlannedVUs: 2},
				{TimeOffset: time.Second, PlannedVUs: 2},
				{TimeOffset: 2 * time.Second},
			},
		},
		"empty": executionRequirementsConfig{name: "empty"},
	}

	want := []ExecutionStep{
		{TimeOffset: 0, PlannedVUs: 3, MaxUnplannedVUs: 2},
		{TimeOffset: 0, PlannedVUs: 5, MaxUnplannedVUs: 5},
		{TimeOffset: time.Second, PlannedVUs: 2, MaxUnplannedVUs: 8},
		{TimeOffset: time.Second, PlannedVUs: 4, MaxUnplannedVUs: 6},
		{TimeOffset: time.Second, PlannedVUs: 1, MaxUnplannedVUs: 6},
		{TimeOffset: time.Second, PlannedVUs: 3, MaxUnplannedVUs: 6},
		{TimeOffset: 2 * time.Second, PlannedVUs: 3, MaxUnplannedVUs: 1},
		{TimeOffset: 2 * time.Second, PlannedVUs: 2},
		{TimeOffset: 3 * time.Second},
	}
	require.Equal(t, want, configs.GetFullExecutionRequirements(nil))
	require.Equal(t, []ExecutionStep{}, ScenarioConfigs{}.GetFullExecutionRequirements(nil))
	require.Equal(t, []ExecutionStep{}, ScenarioConfigs{
		"empty": executionRequirementsConfig{name: "empty"},
	}.GetFullExecutionRequirements(nil))
}

func TestGetFullExecutionRequirementsRandomized(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewPCG(2576, 1362)) // fixed seed for reproducibility
	for range 100 {
		configs := make(ScenarioConfigs)
		for i := range rng.IntN(20) {
			name := fmt.Sprintf("scenario-%d", i)
			config := executionRequirementsConfig{
				name:      name,
				startTime: time.Duration(rng.IntN(4)) * time.Second,
			}
			var offset time.Duration
			for range rng.IntN(20) {
				offset += time.Duration(rng.IntN(3)) * time.Second
				config.steps = append(config.steps, ExecutionStep{
					TimeOffset:      offset,
					PlannedVUs:      uint64(rng.IntN(10)),
					MaxUnplannedVUs: uint64(rng.IntN(10)),
				})
			}
			configs[name] = config
		}
		require.Equal(t, sumExecutionRequirements(configs), configs.GetFullExecutionRequirements(nil))
	}
}

// sumExecutionRequirements walks each distinct time offset, recomputing totals from scratch
// after each scenario transition. This provides an independent reference for the running totals.
func sumExecutionRequirements(configs ScenarioConfigs) []ExecutionStep {
	sorted := configs.GetSortedConfigs()
	times := make(map[time.Duration]struct{})
	for _, config := range sorted {
		for _, step := range config.GetExecutionRequirements(nil) {
			times[config.GetStartTime()+step.TimeOffset] = struct{}{}
		}
	}
	offsets := make([]time.Duration, 0, len(times))
	for offset := range times {
		offsets = append(offsets, offset)
	}
	slices.Sort(offsets)

	current := make([]ExecutionStep, len(sorted))
	next := make([]int, len(sorted))
	result := []ExecutionStep{}
	for _, offset := range offsets {
		for i, config := range sorted {
			steps := config.GetExecutionRequirements(nil)
			for next[i] < len(steps) && config.GetStartTime()+steps[next[i]].TimeOffset == offset {
				current[i] = steps[next[i]]
				next[i]++
				total := ExecutionStep{TimeOffset: offset}
				for _, step := range current {
					total.PlannedVUs += step.PlannedVUs
					total.MaxUnplannedVUs += step.MaxUnplannedVUs
				}
				if len(result) == 0 || result[len(result)-1].PlannedVUs != total.PlannedVUs ||
					result[len(result)-1].MaxUnplannedVUs != total.MaxUnplannedVUs {
					result = append(result, total)
				}
			}
		}
	}
	return result
}

func BenchmarkGetFullExecutionRequirements(b *testing.B) {
	for _, count := range []int{1, 10, 100, 1000} {
		b.Run(fmt.Sprintf("%d-scenarios", count), func(b *testing.B) {
			configs := make(ScenarioConfigs, count)
			for i := range count {
				name := fmt.Sprintf("scenario-%d", i)
				config := executionRequirementsConfig{
					name:      name,
					startTime: time.Duration(i%3) * time.Second,
				}
				for j := range 20 {
					config.steps = append(config.steps, ExecutionStep{
						TimeOffset:      time.Duration(j) * time.Second,
						PlannedVUs:      uint64(j + 1),
						MaxUnplannedVUs: uint64((i + j) % 6),
					})
				}
				config.steps = append(config.steps, ExecutionStep{TimeOffset: 20 * time.Second})
				configs[name] = config
			}
			b.ReportAllocs()
			for b.Loop() {
				configs.GetFullExecutionRequirements(nil)
			}
		})
	}
}
