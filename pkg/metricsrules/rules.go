package metricsrules

import (
	"fmt"
	"strings"
)

type MetricQueryParams struct {
	MetricType       string
	IsMonotonic      bool
	Temporality      string // cumulative, delta, unspecified
	TimeAggregation  string
	SpaceAggregation string
	ReduceTo         string // required by SigNoz for scalar requests
}

type ResolvedAggregation struct {
	TimeAggregation  string
	SpaceAggregation string
	ReduceTo         string
	Decisions        []string
	Warnings         []string
}

// ApplyDefaults fills missing time and space aggregations. Only the caller knows
// whether to reduce a scalar to the latest value, peak, or total. SigNoz validates
// combinations, including rate with sum on histogram buckets.
func ApplyDefaults(p MetricQueryParams, requestType string) (ResolvedAggregation, error) {
	r := ResolvedAggregation{}

	metricType := strings.ToLower(p.MetricType)

	switch metricType {
	case "gauge":
		applyGaugeDefaults(p, &r)
	case "sum":
		if p.IsMonotonic {
			applyCounterDefaults(p, &r)
		} else {
			applyNonMonotonicSumDefaults(p, &r)
		}
	case "histogram", "exponential_histogram":
		applyHistogramDefaults(p, metricType, &r)
	case "summary":
		if p.TimeAggregation == "" || p.SpaceAggregation == "" {
			return r, fmt.Errorf("summary metrics have no default aggregation; pass timeAggregation and spaceAggregation, for example timeAggregation avg and spaceAggregation max on the .quantile series")
		}
		r.TimeAggregation, r.SpaceAggregation = p.TimeAggregation, p.SpaceAggregation
		r.Decisions = append(r.Decisions,
			fmt.Sprintf("timeAggregation: %s (caller-provided)", p.TimeAggregation),
			fmt.Sprintf("spaceAggregation: %s (caller-provided)", p.SpaceAggregation))
	default:
		return r, fmt.Errorf("unknown metricType %q; valid values: gauge, sum, histogram, exponential_histogram, summary", p.MetricType)
	}

	if requestType == "scalar" && p.ReduceTo != "" {
		r.ReduceTo = p.ReduceTo
		r.Decisions = append(r.Decisions, fmt.Sprintf("reduceTo: %s (caller-provided)", p.ReduceTo))
	}

	return r, nil
}

func applyGaugeDefaults(p MetricQueryParams, r *ResolvedAggregation) {
	if p.TimeAggregation != "" {
		r.TimeAggregation = p.TimeAggregation
		r.Decisions = append(r.Decisions, fmt.Sprintf("timeAggregation: %s (caller-provided)", p.TimeAggregation))
	} else {
		r.TimeAggregation = "avg"
		r.Decisions = append(r.Decisions, "timeAggregation: avg (default for gauge: averages samples within each time bucket)")
	}

	if p.SpaceAggregation != "" {
		r.SpaceAggregation = p.SpaceAggregation
		r.Decisions = append(r.Decisions, fmt.Sprintf("spaceAggregation: %s (caller-provided)", p.SpaceAggregation))
	} else {
		r.SpaceAggregation = "sum"
		r.Decisions = append(r.Decisions, "spaceAggregation: sum (default for gauge: sums across series/dimensions)")
	}
}

func applyCounterDefaults(p MetricQueryParams, r *ResolvedAggregation) {
	if p.TimeAggregation != "" {
		r.TimeAggregation = p.TimeAggregation
		r.Decisions = append(r.Decisions, fmt.Sprintf("timeAggregation: %s (caller-provided)", p.TimeAggregation))
	} else {
		r.TimeAggregation = "rate"
		r.Decisions = append(r.Decisions, "timeAggregation: rate (default for monotonic counter: per-second rate of change)")
	}

	if p.SpaceAggregation != "" {
		r.SpaceAggregation = p.SpaceAggregation
		r.Decisions = append(r.Decisions, fmt.Sprintf("spaceAggregation: %s (caller-provided)", p.SpaceAggregation))
	} else {
		r.SpaceAggregation = "sum"
		r.Decisions = append(r.Decisions, "spaceAggregation: sum (default for counter: sums rates across series)")
	}
}

func applyNonMonotonicSumDefaults(p MetricQueryParams, r *ResolvedAggregation) {
	if p.TimeAggregation != "" {
		r.TimeAggregation = p.TimeAggregation
		r.Decisions = append(r.Decisions, fmt.Sprintf("timeAggregation: %s (caller-provided)", p.TimeAggregation))
	} else {
		r.TimeAggregation = "avg"
		r.Decisions = append(r.Decisions, "timeAggregation: avg (default for non-monotonic sum)")
	}

	if p.SpaceAggregation != "" {
		r.SpaceAggregation = p.SpaceAggregation
		r.Decisions = append(r.Decisions, fmt.Sprintf("spaceAggregation: %s (caller-provided)", p.SpaceAggregation))
	} else {
		r.SpaceAggregation = "sum"
		r.Decisions = append(r.Decisions, "spaceAggregation: sum (default for non-monotonic sum)")
	}
}

func applyHistogramDefaults(p MetricQueryParams, metricType string, r *ResolvedAggregation) {
	// Percentiles need no time aggregation; a caller who reads the buckets
	// (for example rate with sum, grouped by le) sets one.
	if p.TimeAggregation != "" {
		r.TimeAggregation = p.TimeAggregation
		r.Decisions = append(r.Decisions, fmt.Sprintf("timeAggregation: %s (caller-provided)", p.TimeAggregation))
	} else {
		r.Decisions = append(r.Decisions, fmt.Sprintf("timeAggregation: (empty), automatic for %s percentiles", metricType))
	}

	if p.SpaceAggregation != "" {
		r.SpaceAggregation = p.SpaceAggregation
		r.Decisions = append(r.Decisions, fmt.Sprintf("spaceAggregation: %s (caller-provided)", p.SpaceAggregation))
	} else {
		r.SpaceAggregation = "p99"
		r.Decisions = append(r.Decisions, fmt.Sprintf("spaceAggregation: p99 (default for %s: 99th percentile)", metricType))
	}
}
