// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package aggregate

import (
	"context"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/internal/finish"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

var m2DefaultBounds = []float64{0, 5, 10, 25, 50, 75, 100, 250, 500, 750, 1000, 2500, 5000, 7500, 10000}

func TestM2ModeActive(t *testing.T) {
	t.Logf(
		"mode=%s diff=%v realloc=%v GOMAXPROCS=%d sizeof(resettableCounter[int64])=%d sizeof(resettableUint64Counter)=%d sizeof(hotColdHistogramPoint[int64])=%d sizeof(expoHistogramDataPoint[int64])=%d sizeof(finishSumValue[int64])=%d sizeof(finishHistogramPoint[int64])=%d",
		syncCounterResettableMode,
		syncCounterDiffActive,
		syncCounterReallocActive,
		runtime.GOMAXPROCS(0),
		unsafe.Sizeof(resettableCounter[int64]{}),
		unsafe.Sizeof(resettableUint64Counter{}),
		unsafe.Sizeof(hotColdHistogramPoint[int64]{}),
		unsafe.Sizeof(expoHistogramDataPoint[int64]{}),
		unsafe.Sizeof(finishSumValue[int64]{}),
		unsafe.Sizeof(finishHistogramPoint[int64]{}),
	)
}

func TestCounterDiffFloatPrecision(t *testing.T) {
	ctx := context.Background()
	attr := attribute.NewSet(attribute.String("k", "v"))

	t.Run("delta_sum_float64_after_1e16", func(t *testing.T) {
		in, out := Builder[float64]{
			Temporality: metricdata.DeltaTemporality,
		}.Sum(true)

		var agg metricdata.Aggregation
		in(ctx, 1e16, attr)
		require.Equal(t, 1, out(&agg))
		sum1 := agg.(metricdata.Sum[float64])
		require.Equal(t, 1e16, sum1.DataPoints[0].Value)

		// Cycle 2: add 1.0. Because deltaSum uses hotColdMap (2 buffers), run
		// two cycles so both buffers are exercised and check the cycle that
		// reuses the buffer holding prev=1e16.
		in(ctx, 1.0, attr)
		require.Equal(t, 1, out(&agg))
		sum2 := agg.(metricdata.Sum[float64])
		assert.Equal(t, 1.0, sum2.DataPoints[0].Value, "fresh cold buffer in cycle 2 should preserve 1.0")

		// Cycle 3 reuses buffer 0 (which held 1e16 in cycle 1).
		in(ctx, 1.0, attr)
		require.Equal(t, 1, out(&agg))
		sum3 := agg.(metricdata.Sum[float64])
		got := sum3.DataPoints[0].Value
		if syncCounterDiffActive {
			// On buffer 0, c.Value() is float64(1e16) + 1.0 == 1e16, so diff == 0.0.
			assert.Equal(t, 0.0, got, "counterdiff must lose 1.0 after 1e16 due to float64 rounding")
			t.Logf("counterdiff: cycle 3 after 1e16 returned %.1f (precision lost!)", got)
		} else {
			assert.Equal(t, 1.0, got, "baseline/realloc must preserve 1.0 after reset")
			t.Logf("%s: cycle 3 after 1e16 returned %.1f (exact)", syncCounterResettableMode, got)
		}
	})

	t.Run("cumulative_histogram_50_cycles_no_quadratic_growth", func(t *testing.T) {
		in, out := Builder[float64]{
			Temporality: metricdata.CumulativeTemporality,
		}.ExplicitBucketHistogram(m2DefaultBounds, false, false)

		var agg metricdata.Aggregation
		for cycle := 1; cycle <= 50; cycle++ {
			in(ctx, 12.5, attr)
			require.Equal(t, 1, out(&agg))
			h := agg.(metricdata.Histogram[float64])
			require.Len(t, h.DataPoints, 1)
			assert.Equal(t, uint64(cycle), h.DataPoints[0].Count)
			assert.Equal(t, float64(cycle)*12.5, h.DataPoints[0].Sum)
		}
	})
}

func measureM2Heap(t *testing.T, label string, card int, build func([]attribute.Set) any) {
	t.Helper()
	attrs := makeSyncCounterAttrSets(card)
	runtime.GC()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	keep := build(attrs)

	runtime.GC()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	const gcRuns = 10
	gcStart := time.Now()
	for range gcRuns {
		runtime.GC()
	}
	gcAvg := time.Since(gcStart) / gcRuns

	deltaAlloc := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	deltaInuse := int64(after.HeapInuse) - int64(before.HeapInuse)
	deltaObjs := int64(after.HeapObjects) - int64(before.HeapObjects)

	t.Logf(
		"mode=%s GOMAXPROCS=%d kind=%s card=%d delta_heap_alloc=%d B (%.1f B/series) delta_heap_inuse=%d B (%.1f B/series) live_objs_delta=%d avg_gc=%v",
		syncCounterResettableMode,
		runtime.GOMAXPROCS(0),
		label,
		card,
		deltaAlloc,
		float64(deltaAlloc)/float64(card),
		deltaInuse,
		float64(deltaInuse)/float64(card),
		deltaObjs,
		gcAvg,
	)
	runtime.KeepAlive(keep)
	runtime.KeepAlive(attrs)
}

func TestM2HistogramHeapAndGC(t *testing.T) {
	ctx := context.Background()
	const card = 1000
	bucketValues := []int64{-1, 1, 7, 15, 30, 60, 80, 150, 300, 600, 800, 1500, 3000, 6000, 8000, 15000}

	measureM2Heap(t, "CumHist_1BucketTouched", card, func(attrs []attribute.Set) any {
		in, out := Builder[int64]{
			Temporality: metricdata.CumulativeTemporality,
		}.ExplicitBucketHistogram(m2DefaultBounds, false, false)
		for _, a := range attrs {
			in(ctx, 150, a)
		}
		var agg metricdata.Aggregation
		require.Equal(t, card, out(&agg))
		// Write once more so both hot/cold buffers have touched bucket.
		for _, a := range attrs {
			in(ctx, 150, a)
		}
		return out
	})

	measureM2Heap(t, "CumHist_All16BucketsTouched", card, func(attrs []attribute.Set) any {
		in, out := Builder[int64]{
			Temporality: metricdata.CumulativeTemporality,
		}.ExplicitBucketHistogram(m2DefaultBounds, false, false)
		for _, a := range attrs {
			for _, v := range bucketValues {
				in(ctx, v, a)
			}
		}
		var agg metricdata.Aggregation
		require.Equal(t, card, out(&agg))
		for _, a := range attrs {
			for _, v := range bucketValues {
				in(ctx, v, a)
			}
		}
		return out
	})

	measureM2Heap(t, "DeltaHist_All16BucketsTouched", card, func(attrs []attribute.Set) any {
		in, out := Builder[int64]{
			Temporality: metricdata.DeltaTemporality,
		}.ExplicitBucketHistogram(m2DefaultBounds, false, false)
		for _, a := range attrs {
			for _, v := range bucketValues {
				in(ctx, v, a)
			}
		}
		return out
	})

	measureM2Heap(t, "CumExpoHist_16Bins", card, func(attrs []attribute.Set) any {
		in, out := Builder[int64]{
			Temporality: metricdata.CumulativeTemporality,
		}.ExponentialBucketHistogram(160, 20, false, false)
		for _, a := range attrs {
			for k := range 16 {
				in(ctx, int64(1)<<k, a)
			}
		}
		var agg metricdata.Aggregation
		require.Equal(t, card, out(&agg))
		for _, a := range attrs {
			for k := range 16 {
				in(ctx, int64(1)<<k, a)
			}
		}
		return out
	})

	measureM2Heap(t, "DeltaExpoHist_16Bins", card, func(attrs []attribute.Set) any {
		in, out := Builder[int64]{
			Temporality: metricdata.DeltaTemporality,
		}.ExponentialBucketHistogram(160, 20, false, false)
		for _, a := range attrs {
			for k := range 16 {
				in(ctx, int64(1)<<k, a)
			}
		}
		return out
	})

	measureM2Heap(t, "FinishHist_Cum_All16BucketsTouched", card, func(attrs []attribute.Set) any {
		fh := Builder[int64]{
			Temporality: metricdata.CumulativeTemporality,
		}.FinishExplicitBucketHistogram(m2DefaultBounds, false, false)
		for _, a := range attrs {
			for _, v := range bucketValues {
				fh.Measure(ctx, v, a)
			}
		}
		return fh
	})
}

func BenchmarkSyncCounterM2(b *testing.B) {
	ctx := context.Background()

	b.Run("Ablation/HotColdWaitGroup", func(b *testing.B) {
		var wg hotColdWaitGroup
		isolateTestingPB()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				idx := wg.start()
				wg.done(idx)
			}
		})
	})

	b.Run("Ablation/FinishLifecycle", func(b *testing.B) {
		var lc finish.Lifecycle
		isolateTestingPB()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				m, ok := lc.AcquireMeasurement()
				if ok {
					m.Release()
				}
			}
		})
	})

	b.Run("Ablation/AtomicMinMaxSteady", func(b *testing.B) {
		var mm atomicMinMax[int64]
		mm.Update(1)
		mm.Update(10000)
		isolateTestingPB()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				mm.Update(150)
			}
		})
	})

	b.Run("DeltaSum/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, _ := Builder[int64]{
					Temporality: metricdata.DeltaTemporality,
				}.Sum(true)
				for _, a := range attrs {
					in(ctx, 1, a)
				}
				runParallelUnbound(b, ctx, in, 1, attrs)
			})
		}
	})

	b.Run("BoundDeltaSum/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				bs := Builder[int64]{
					Temporality: metricdata.DeltaTemporality,
				}.BoundSum(true)
				bounds := make([]BoundMeasure[int64], card)
				for i, a := range attrs {
					bounds[i] = bs.Bind(a)
					bounds[i](ctx, 1)
				}
				runParallelBound(b, ctx, bounds, 1)
			})
		}
	})

	b.Run("CumulativeHistogram/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, _ := Builder[int64]{
					Temporality: metricdata.CumulativeTemporality,
				}.ExplicitBucketHistogram(m2DefaultBounds, false, false)
				for _, a := range attrs {
					in(ctx, 1, a)
					in(ctx, 10000, a)
					in(ctx, 150, a)
				}
				runParallelUnbound(b, ctx, in, 150, attrs)
			})
		}
		b.Run("NoMinMax/Card=1", func(b *testing.B) {
			attrs := makeSyncCounterAttrSets(1)
			in, _ := Builder[int64]{
				Temporality: metricdata.CumulativeTemporality,
			}.ExplicitBucketHistogram(m2DefaultBounds, true, false)
			in(ctx, 150, attrs[0])
			runParallelUnbound(b, ctx, in, 150, attrs)
		})
	})

	b.Run("DeltaHistogram/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, _ := Builder[int64]{
					Temporality: metricdata.DeltaTemporality,
				}.ExplicitBucketHistogram(m2DefaultBounds, false, false)
				for _, a := range attrs {
					in(ctx, 1, a)
					in(ctx, 10000, a)
					in(ctx, 150, a)
				}
				runParallelUnbound(b, ctx, in, 150, attrs)
			})
		}
	})

	b.Run("CumulativeExpoHistogram/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, _ := Builder[int64]{
					Temporality: metricdata.CumulativeTemporality,
				}.ExponentialBucketHistogram(160, 20, false, false)
				for _, a := range attrs {
					in(ctx, 1, a)
					in(ctx, 10000, a)
					in(ctx, 150, a)
				}
				runParallelUnbound(b, ctx, in, 150, attrs)
			})
		}
	})

	b.Run("DeltaExpoHistogram/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, _ := Builder[int64]{
					Temporality: metricdata.DeltaTemporality,
				}.ExponentialBucketHistogram(160, 20, false, false)
				for _, a := range attrs {
					in(ctx, 1, a)
					in(ctx, 10000, a)
					in(ctx, 150, a)
				}
				runParallelUnbound(b, ctx, in, 150, attrs)
			})
		}
	})

	b.Run("FinishSum/Cumulative/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				fs := Builder[int64]{
					Temporality: metricdata.CumulativeTemporality,
				}.FinishSum(true)
				for _, a := range attrs {
					fs.Measure(ctx, 1, a)
				}
				runParallelUnbound(b, ctx, fs.Measure, 1, attrs)
			})
		}
	})

	b.Run("FinishHistogram/Cumulative/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				fh := Builder[int64]{
					Temporality: metricdata.CumulativeTemporality,
				}.FinishExplicitBucketHistogram(m2DefaultBounds, false, false)
				for _, a := range attrs {
					fh.Measure(ctx, 1, a)
					fh.Measure(ctx, 10000, a)
					fh.Measure(ctx, 150, a)
				}
				runParallelUnbound(b, ctx, fh.Measure, 150, attrs)
			})
		}
	})

	b.Run("CollectCycle/DeltaSum/Card=1000", func(b *testing.B) {
		attrs := makeSyncCounterAttrSets(1000)
		in, out := Builder[int64]{
			Temporality: metricdata.DeltaTemporality,
		}.Sum(true)
		var agg metricdata.Aggregation
		for _, a := range attrs {
			in(ctx, 1, a)
		}
		out(&agg)
		for _, a := range attrs {
			in(ctx, 1, a)
		}
		out(&agg)
		b.ResetTimer()
		for range b.N {
			for _, a := range attrs {
				in(ctx, 1, a)
			}
			out(&agg)
		}
	})

	b.Run("CollectCycle/CumulativeHistogram/Card=100", func(b *testing.B) {
		attrs := makeSyncCounterAttrSets(100)
		in, out := Builder[int64]{
			Temporality: metricdata.CumulativeTemporality,
		}.ExplicitBucketHistogram(m2DefaultBounds, false, false)
		vals := []int64{1, 7, 15, 30, 60, 80, 150, 300, 600, 800, 1500, 3000, 6000, 8000, 15000, -1}
		var agg metricdata.Aggregation
		for _, a := range attrs {
			for _, v := range vals {
				in(ctx, v, a)
			}
		}
		out(&agg)
		for _, a := range attrs {
			for _, v := range vals {
				in(ctx, v, a)
			}
		}
		out(&agg)
		b.ResetTimer()
		for range b.N {
			for _, a := range attrs {
				for _, v := range vals {
					in(ctx, v, a)
				}
			}
			out(&agg)
		}
	})

	// Unused import guard for sync/atomic if needed.
	_ = (*atomic.Uint64)(nil)
}
