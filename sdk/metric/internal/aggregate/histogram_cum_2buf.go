// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !go1.28 || !counterdiff || counterrealloc

package aggregate

import "go.opentelemetry.io/otel/sdk/metric/metricdata"

type cumulativeHistogramAccum[N int64 | float64] struct{}

func (*cumulativeHistogramAccum[N]) initCumAccum(int) {}

func collectCumulativePoint[N int64 | float64](
	val *hotColdHistogramPoint[N],
	readIdx coldIdx,
	dp *metricdata.HistogramDataPoint[N],
	noMinMax, noSum bool,
) {
	dp.Count = val.hotColdPoint[readIdx].loadCountsInto(&dp.BucketCounts)
	if !noSum {
		dp.Sum = val.hotColdPoint[readIdx].total.load()
	} else {
		var zero N
		dp.Sum = zero
	}
	if !noMinMax && val.hotColdPoint[readIdx].minMax.set.Load() {
		dp.Min = metricdata.NewExtrema(val.hotColdPoint[readIdx].minMax.minimum.Load())
		dp.Max = metricdata.NewExtrema(val.hotColdPoint[readIdx].minMax.maximum.Load())
	} else {
		dp.Min = metricdata.Extrema[N]{}
		dp.Max = metricdata.Extrema[N]{}
	}
	// Once we've read the point, merge it back into the hot histogram
	// point since it is cumulative.
	hotIdx := hotIdx((readIdx + 1) % 2)
	val.hotColdPoint[readIdx].mergeIntoAndReset(&val.hotColdPoint[hotIdx], noMinMax, noSum)
}

func snapshotInternalCounts[N int64 | float64](hcHistPt *hotColdHistogramPoint[N], noMinMax bool) []uint64 {
	readIdx := hcHistPt.hcwg.swapHotAndWait()
	var bucketCounts []uint64
	hcHistPt.hotColdPoint[readIdx].loadCountsInto(&bucketCounts)
	hotIdx := (readIdx + 1) % 2
	hcHistPt.hotColdPoint[readIdx].mergeIntoAndReset(&hcHistPt.hotColdPoint[hotIdx], noMinMax, false)
	return bucketCounts
}
