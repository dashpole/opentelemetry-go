// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build go1.28 && counterdiff && !counterrealloc

package aggregate

import "go.opentelemetry.io/otel/sdk/metric/metricdata"

// cumulativeHistogramAccum adds a plain non-atomic 3rd cumulative buffer used
// only during single-threaded collect(). This prevents O(k^2) counter growth
// when hotColdPoint uses collect-time diffing without zeroing.
type cumulativeHistogramAccum[N int64 | float64] struct {
	cumCounts    []uint64
	cumTotal     N
	cumMin       N
	cumMax       N
	cumMinMaxSet bool
}

func (a *cumulativeHistogramAccum[N]) initCumAccum(buckets int) {
	a.cumCounts = make([]uint64, buckets)
}

func collectCumulativePoint[N int64 | float64](
	val *hotColdHistogramPoint[N],
	readIdx coldIdx,
	dp *metricdata.HistogramDataPoint[N],
	noMinMax, noSum bool,
) {
	cold := &val.hotColdPoint[readIdx]
	counts := reset(dp.BucketCounts, len(val.cumCounts), len(val.cumCounts))
	var totalCount uint64
	for i := range val.cumCounts {
		val.cumCounts[i] += cold.counts[i].loadAndReset()
		c := val.cumCounts[i]
		counts[i] = c
		totalCount += c
	}
	dp.BucketCounts = counts
	dp.Count = totalCount

	if !noSum {
		val.cumTotal += cold.total.loadAndReset()
		dp.Sum = val.cumTotal
	} else {
		var zero N
		dp.Sum = zero
	}

	if !noMinMax {
		if cold.minMax.set.Load() {
			mn := cold.minMax.minimum.Load()
			mx := cold.minMax.maximum.Load()
			if !val.cumMinMaxSet {
				val.cumMin = mn
				val.cumMax = mx
				val.cumMinMaxSet = true
			} else {
				if mn < val.cumMin {
					val.cumMin = mn
				}
				if mx > val.cumMax {
					val.cumMax = mx
				}
			}
		}
		if val.cumMinMaxSet {
			dp.Min = metricdata.NewExtrema(val.cumMin)
			dp.Max = metricdata.NewExtrema(val.cumMax)
		} else {
			dp.Min = metricdata.Extrema[N]{}
			dp.Max = metricdata.Extrema[N]{}
		}
	} else {
		dp.Min = metricdata.Extrema[N]{}
		dp.Max = metricdata.Extrema[N]{}
	}
}

func snapshotInternalCounts[N int64 | float64](hcHistPt *hotColdHistogramPoint[N], _ bool) []uint64 {
	out := make([]uint64, len(hcHistPt.cumCounts))
	copy(out, hcHistPt.cumCounts)
	return out
}
