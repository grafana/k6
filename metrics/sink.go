package metrics

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"
)

var (
	_ Sink = &CounterSink{}
	_ Sink = &GaugeSink{}
	_ Sink = NewTrendSink()
	_ Sink = &RateSink{}
)

// Sink is a sample sink which will accumulate data in specific way
type Sink interface {
	Add(s Sample)                              // Add a sample to the sink.
	Format(t time.Duration) map[string]float64 // Data for thresholds.
	IsEmpty() bool                             // Check if the Sink is empty.
}

// NewSink creates the related Sink for
// the provided MetricType.
func NewSink(mt MetricType) Sink {
	var sink Sink
	switch mt {
	case Counter:
		sink = &CounterSink{}
	case Gauge:
		sink = &GaugeSink{}
	case Trend:
		sink = NewTrendSink()
	case Rate:
		sink = &RateSink{}
	default:
		// Should not be possible to create
		// an invalid metric type except for specific
		// and controlled tests
		panic(fmt.Sprintf("MetricType %q is not supported", mt))
	}
	return sink
}

// CounterSink is a sink that represents a Counter
type CounterSink struct {
	Value float64
	First time.Time
}

// Add a single sample to the sink
func (c *CounterSink) Add(s Sample) {
	c.Value += s.Value
	if c.First.IsZero() {
		c.First = s.Time
	}
}

// IsEmpty indicates whether the CounterSink is empty.
func (c *CounterSink) IsEmpty() bool { return c.First.IsZero() }

// Format counter and return a map
func (c *CounterSink) Format(t time.Duration) map[string]float64 {
	return map[string]float64{
		"count": c.Value,
		"rate":  c.Rate(t),
	}
}

// Rate calculates the rate (per second) of the counter,
// based on the given duration.
func (c *CounterSink) Rate(t time.Duration) float64 {
	if t == 0 {
		return 0
	}
	return c.Value / (float64(t) / float64(time.Second))
}

// GaugeSink is a sink represents a Gauge
type GaugeSink struct {
	Value    float64
	Max, Min float64
	minSet   bool
}

// IsEmpty indicates whether the GaugeSink is empty.
func (g *GaugeSink) IsEmpty() bool { return !g.minSet }

// Add a single sample to the sink
func (g *GaugeSink) Add(s Sample) {
	g.Value = s.Value
	if s.Value > g.Max || !g.minSet {
		g.Max = s.Value
	}
	if s.Value < g.Min || !g.minSet {
		g.Min = s.Value
		g.minSet = true
	}
}

// Format gauge and return a map
func (g *GaugeSink) Format(_ time.Duration) map[string]float64 {
	return map[string]float64{"value": g.Value}
}

// NewTrendSink makes a Trend sink with the OpenHistogram circllhist histogram.
func NewTrendSink() *TrendSink {
	return &TrendSink{}
}

// TrendSink is a sink for a Trend
type TrendSink struct {
	values    []float64
	sorted    bool
	sortedLen int // how many of the values were sorted by the last P call

	count    uint64
	min, max float64
	sum      float64
}

// IsEmpty indicates whether the TrendSink is empty.
func (t *TrendSink) IsEmpty() bool { return t.count == 0 }

// Add a single sample into the trend
func (t *TrendSink) Add(s Sample) {
	if t.count == 0 {
		t.max, t.min = s.Value, s.Value
	} else {
		if s.Value > t.max {
			t.max = s.Value
		}
		if s.Value < t.min {
			t.min = s.Value
		}
	}

	t.values = append(t.values, s.Value)
	t.sorted = false
	t.count++
	t.sum += s.Value
}

// P calculates the given percentile from sink values.
func (t *TrendSink) P(pct float64) float64 {
	switch t.count {
	case 0:
		return 0
	case 1:
		return t.values[0]
	default:
		if !t.sorted {
			t.sort()
		}

		// If percentile falls on a value in Values slice, we return that value.
		// If percentile does not fall on a value in Values slice, we calculate (linear interpolation)
		// the value that would fall at percentile, given the values above and below that percentile.
		i := pct * (float64(t.count) - 1.0)
		j := t.values[int(math.Floor(i))]
		k := t.values[int(math.Ceil(i))]
		f := i - math.Floor(i)
		return j + (k-j)*f
	}
}

// sort sorts the values added since the last call and merges them with the older ones. Thresholds
// need the percentiles every 2 seconds, and sorting all values each time gets slow in long tests.
func (t *TrendSink) sort() {
	slices.Sort(t.values[t.sortedLen:])
	if t.sortedLen > 0 {
		added := slices.Clone(t.values[t.sortedLen:])
		for i, j := t.sortedLen-1, len(added)-1; j >= 0; {
			if i >= 0 && cmp.Less(added[j], t.values[i]) {
				t.values[i+j+1] = t.values[i]
				i--
			} else {
				t.values[i+j+1] = added[j]
				j--
			}
		}
	}
	t.sortedLen = len(t.values)
	t.sorted = true
}

// Min returns the minimum value.
func (t *TrendSink) Min() float64 {
	return t.min
}

// Max returns the maximum value.
func (t *TrendSink) Max() float64 {
	return t.max
}

// Count returns the number of recorded values.
func (t *TrendSink) Count() uint64 {
	return t.count
}

// Avg returns the average (i.e. mean) value.
func (t *TrendSink) Avg() float64 {
	if t.count > 0 {
		return t.sum / float64(t.count)
	}
	return 0
}

// Total returns the total (i.e. "sum") value for all measurements.
func (t *TrendSink) Total() float64 {
	return t.sum
}

// Format trend and return a map
func (t *TrendSink) Format(_ time.Duration) map[string]float64 {
	// TODO: respect the summaryTrendStats for REST API
	return map[string]float64{
		"min":   t.Min(),
		"max":   t.Max(),
		"avg":   t.Avg(),
		"med":   t.P(0.5),
		"p(90)": t.P(0.90),
		"p(95)": t.P(0.95),
	}
}

// RateSink is a sink for a rate
type RateSink struct {
	Trues int64
	Total int64
}

// IsEmpty indicates whether the RateSink is empty.
func (r *RateSink) IsEmpty() bool { return r.Total == 0 }

// Add a single sample to the rate
func (r *RateSink) Add(s Sample) {
	r.Total++
	if s.Value != 0 {
		r.Trues++
	}
}

// Format rate and return a map
func (r RateSink) Format(_ time.Duration) map[string]float64 {
	var rate float64
	if r.Total > 0 {
		rate = float64(r.Trues) / float64(r.Total)
	}

	return map[string]float64{"rate": rate}
}
