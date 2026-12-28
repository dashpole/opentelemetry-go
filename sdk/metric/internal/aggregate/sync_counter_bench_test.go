// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package aggregate

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/trace"
)

func TestSyncCounterActive(t *testing.T) {
	t.Logf(
		"syncCounterCumulativeActive=%v sizeof(cumulativeCounter[int64])=%d sizeof(cumulativeSumValue[int64])=%d sizeof(boundCumulativeSumValue[int64])=%d GOMAXPROCS=%d",
		syncCounterCumulativeActive,
		unsafe.Sizeof(cumulativeCounter[int64]{}),
		unsafe.Sizeof(cumulativeSumValue[int64]{}),
		unsafe.Sizeof(boundCumulativeSumValue[int64]{}),
		runtime.GOMAXPROCS(0),
	)
}

func TestCumulativeCounterPrecisionAndMonotonicity(t *testing.T) {
	t.Run("int64_above_2_53", func(t *testing.T) {
		tests := []struct {
			name   string
			values []int64
			want   int64
		}{
			{name: "above 2^53", values: []int64{(1 << 53) + 1}, want: (1 << 53) + 1},
			{name: "above 2^53 plus one", values: []int64{(1 << 53) + 1, 1}, want: (1 << 53) + 2},
			{name: "below -2^53", values: []int64{-(1 << 53) - 1}, want: -(1 << 53) - 1},
			{name: "MaxInt64", values: []int64{math.MaxInt64}, want: math.MaxInt64},
			{name: "MinInt64", values: []int64{math.MinInt64}, want: math.MinInt64},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var c cumulativeCounter[int64]
				for _, v := range tt.values {
					c.add(v)
				}
				assert.Equal(t, tt.want, c.load())
			})
		}
	})

	t.Run("float64_above_2_53_documented_delta", func(t *testing.T) {
		var c cumulativeCounter[float64]
		const big = float64(int64(1) << 53)
		c.add(big)
		c.add(1.0)
		got := c.load()
		assert.Equal(t, big, got)
		if syncCounterCumulativeActive {
			t.Logf("sync.Counter[float64]: 2^53 + 1.0 = %.0f (IEEE-754 float64 behavior)", got)
		} else {
			t.Logf("atomicCounter[float64]: 2^53 + 1.0 = %.0f (nInt split; float64(2^53+1) rounds to 2^53)", got)
		}
		// Adding 1.0 twice after 2^53 differs when accumulated on the same P:
		// atomicCounter preserves +2.0 via nInt, whereas pure IEEE-754 float64
		// on a single P rounds each +1.0 back to 2^53 (if +1.0 runs on a
		// different P, Value() sums shards in P-order and can still yield 2^53+2).
		var c2 cumulativeCounter[float64]
		c2.add(big)
		c2.add(1.0)
		c2.add(1.0)
		got2 := c2.load()
		if syncCounterCumulativeActive {
			assert.True(t, got2 == big || got2 == big+2.0, "unexpected float64 sum: %v", got2)
			t.Logf("sync.Counter[float64]: 2^53 + 1.0 + 1.0 = %.0f (diff=%.0f from exact 2^53+2)", got2, (big+2)-got2)
		} else {
			assert.Equal(t, big+2.0, got2)
			t.Logf("atomicCounter[float64]: 2^53 + 1.0 + 1.0 = %.0f (exact via nInt)", got2)
		}
	})

	t.Run("monotonic_concurrent_collect_unbound", func(t *testing.T) {
		in, out := Builder[int64]{
			Temporality: metricdata.CumulativeTemporality,
		}.Sum(true)
		attr := attribute.NewSet(attribute.String("k", "v"))

		const (
			writers = 8
			iters   = 20000
		)
		var done atomic.Bool
		var wg sync.WaitGroup
		for range writers {
			wg.Go(func() {
				ctx := context.Background()
				for range iters {
					in(ctx, 1, attr)
				}
			})
		}
		go func() {
			wg.Wait()
			done.Store(true)
		}()

		var prev int64
		var agg metricdata.Aggregation
		for !done.Load() {
			n := out(&agg)
			if n > 0 {
				sum := agg.(metricdata.Sum[int64])
				require.Len(t, sum.DataPoints, 1)
				curr := sum.DataPoints[0].Value
				require.GreaterOrEqual(t, curr, prev, "monotonic cumulative sum decreased")
				prev = curr
			}
			runtime.Gosched()
		}
		wg.Wait()

		n := out(&agg)
		require.Equal(t, 1, n)
		sum := agg.(metricdata.Sum[int64])
		assert.Equal(t, int64(writers*iters), sum.DataPoints[0].Value)
	})

	t.Run("monotonic_concurrent_collect_bound", func(t *testing.T) {
		bs := Builder[int64]{
			Temporality: metricdata.CumulativeTemporality,
		}.BoundSum(true)
		attr := attribute.NewSet(attribute.String("k", "v"))
		bound := bs.Bind(attr)

		const (
			writers = 8
			iters   = 20000
		)
		var done atomic.Bool
		var wg sync.WaitGroup
		for range writers {
			wg.Go(func() {
				ctx := context.Background()
				for range iters {
					bound(ctx, 1)
				}
			})
		}
		go func() {
			wg.Wait()
			done.Store(true)
		}()

		var prev int64
		var agg metricdata.Aggregation
		for !done.Load() {
			n := bs.ComputeAggregation(&agg)
			if n > 0 {
				sum := agg.(metricdata.Sum[int64])
				require.Len(t, sum.DataPoints, 1)
				curr := sum.DataPoints[0].Value
				require.GreaterOrEqual(t, curr, prev, "monotonic bound cumulative sum decreased")
				prev = curr
			}
			runtime.Gosched()
		}
		wg.Wait()

		n := bs.ComputeAggregation(&agg)
		require.Equal(t, 1, n)
		sum := agg.(metricdata.Sum[int64])
		assert.Equal(t, int64(writers*iters), sum.DataPoints[0].Value)
	})
}

func makeSyncCounterAttrSets(n int) []attribute.Set {
	attrs := make([]attribute.Set, n)
	for i := range n {
		attrs[i] = attribute.NewSet(
			attribute.Int("series", i),
			attribute.String("service", "otel-bench"),
		)
	}
	return attrs
}

func TestSyncCounterCumulativeSumHeapAndGC(t *testing.T) {
	ctx := context.Background()
	procs := runtime.GOMAXPROCS(0)
	for _, card := range []int{1, 10, 1000, 10000} {
		attrs := makeSyncCounterAttrSets(card)

		runtime.GC()
		runtime.GC()
		var before runtime.MemStats
		runtime.ReadMemStats(&before)

		in, out := Builder[int64]{
			Temporality: metricdata.CumulativeTemporality,
		}.Sum(true)
		for _, a := range attrs {
			in(ctx, 1, a)
		}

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

		var agg metricdata.Aggregation
		gotCount := out(&agg)
		require.Equal(t, card, gotCount)

		var deltaAlloc int64
		if after.HeapAlloc >= before.HeapAlloc {
			deltaAlloc = int64(after.HeapAlloc - before.HeapAlloc)
		} else {
			deltaAlloc = -int64(before.HeapAlloc - after.HeapAlloc)
		}
		var deltaInuse int64
		if after.HeapInuse >= before.HeapInuse {
			deltaInuse = int64(after.HeapInuse - before.HeapInuse)
		} else {
			deltaInuse = -int64(before.HeapInuse - after.HeapInuse)
		}

		t.Logf(
			"mode_synccounter=%v GOMAXPROCS=%d card=%d delta_heap_alloc=%d B (%.1f B/series) delta_heap_inuse=%d B (%.1f B/series) live_objs_delta=%d avg_gc=%v",
			syncCounterCumulativeActive,
			procs,
			card,
			deltaAlloc,
			float64(deltaAlloc)/float64(card),
			deltaInuse,
			float64(deltaInuse)/float64(card),
			int64(after.HeapObjects)-int64(before.HeapObjects),
			gcAvg,
		)
		runtime.KeepAlive(in)
		runtime.KeepAlive(out)
		runtime.KeepAlive(attrs)
	}
}

func sampledContext() context.Context {
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: trace.FlagsSampled,
	})
	return trace.ContextWithSpanContext(context.Background(), sc)
}

func exemplarReservoirFunc[N int64 | float64]() func(attribute.Set) FilteredExemplarReservoir[N] {
	return func(a attribute.Set) FilteredExemplarReservoir[N] {
		return NewFilteredExemplarReservoir[N](
			exemplar.TraceBasedFilter,
			exemplar.FixedSizeReservoirProvider(1)(a),
		)
	}
}

// isolateTestingPB allocates immutable 32-byte pointer-containing (scan-class)
// spacers before b.RunParallel so testing.PB (a 32-byte scan-class struct
// mutated on every pb.Next()) does not false-share a 64-byte cache line with
// freshly-allocated 32-byte scan-class objects (such as sync.Counter's
// 4-element []*uint64 stripeArr at GOMAXPROCS=4). Called identically in
// baseline and candidate runs.
var pbSpacerSink [8]*[4]*uint64

func isolateTestingPB() {
	for i := range pbSpacerSink {
		pbSpacerSink[i] = new([4]*uint64)
	}
}

func runParallelUnbound[N int64 | float64](b *testing.B, ctx context.Context, in Measure[N], val N, attrs []attribute.Set) {
	isolateTestingPB()
	card := len(attrs)
	if card == 1 {
		attr := attrs[0]
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				in(ctx, val, attr)
			}
		})
		return
	}
	var workerID atomic.Int64
	stride := max(1, card/max(1, runtime.GOMAXPROCS(0)))
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := (int(workerID.Add(1)-1) * stride) % card
		for pb.Next() {
			in(ctx, val, attrs[idx])
			idx++
			if idx == card {
				idx = 0
			}
		}
	})
}

func runParallelBound[N int64 | float64](b *testing.B, ctx context.Context, bounds []BoundMeasure[N], val N) {
	isolateTestingPB()
	card := len(bounds)
	if card == 1 {
		bound := bounds[0]
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				bound(ctx, val)
			}
		})
		return
	}
	var workerID atomic.Int64
	stride := max(1, card/max(1, runtime.GOMAXPROCS(0)))
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := (int(workerID.Add(1)-1) * stride) % card
		for pb.Next() {
			bounds[idx](ctx, val)
			idx++
			if idx == card {
				idx = 0
			}
		}
	})
}

func BenchmarkSyncCounterCumulativeSum(b *testing.B) {
	b.Run("Unbound/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10, 100, 1000, 10000} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, _ := Builder[int64]{
					Temporality: metricdata.CumulativeTemporality,
				}.Sum(true)
				ctx := context.Background()
				for _, a := range attrs {
					in(ctx, 1, a)
				}
				runParallelUnbound(b, ctx, in, 1, attrs)
			})
		}
	})

	b.Run("Unbound/Float64Whole", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, _ := Builder[float64]{
					Temporality: metricdata.CumulativeTemporality,
				}.Sum(true)
				ctx := context.Background()
				for _, a := range attrs {
					in(ctx, 1.0, a)
				}
				runParallelUnbound(b, ctx, in, 1.0, attrs)
			})
		}
	})

	b.Run("Unbound/Float64Frac", func(b *testing.B) {
		for _, card := range []int{1, 10, 1000} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, _ := Builder[float64]{
					Temporality: metricdata.CumulativeTemporality,
				}.Sum(true)
				ctx := context.Background()
				for _, a := range attrs {
					in(ctx, 0.5, a)
				}
				runParallelUnbound(b, ctx, in, 0.5, attrs)
			})
		}
	})

	b.Run("Unbound/Int64/WithExemplarsUnsampled/Card=1", func(b *testing.B) {
		attrs := makeSyncCounterAttrSets(1)
		in, _ := Builder[int64]{
			Temporality:   metricdata.CumulativeTemporality,
			ReservoirFunc: exemplarReservoirFunc[int64](),
		}.Sum(true)
		ctx := context.Background()
		in(ctx, 1, attrs[0])
		runParallelUnbound(b, ctx, in, 1, attrs)
	})

	b.Run("Unbound/Int64/WithExemplarsSampled/Card=1", func(b *testing.B) {
		attrs := makeSyncCounterAttrSets(1)
		in, _ := Builder[int64]{
			Temporality:   metricdata.CumulativeTemporality,
			ReservoirFunc: exemplarReservoirFunc[int64](),
		}.Sum(true)
		ctx := sampledContext()
		in(ctx, 1, attrs[0])
		runParallelUnbound(b, ctx, in, 1, attrs)
	})

	b.Run("Bound/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				bs := Builder[int64]{
					Temporality: metricdata.CumulativeTemporality,
				}.BoundSum(true)
				bounds := make([]BoundMeasure[int64], card)
				ctx := context.Background()
				for i, a := range attrs {
					bounds[i] = bs.Bind(a)
					bounds[i](ctx, 1)
				}
				runParallelBound(b, ctx, bounds, 1)
			})
		}
	})

	b.Run("Bound/Float64Whole/Card=1", func(b *testing.B) {
		attrs := makeSyncCounterAttrSets(1)
		bs := Builder[float64]{
			Temporality: metricdata.CumulativeTemporality,
		}.BoundSum(true)
		bound := bs.Bind(attrs[0])
		ctx := context.Background()
		bound(ctx, 1.0)
		runParallelBound(b, ctx, []BoundMeasure[float64]{bound}, 1.0)
	})

	b.Run("Bound/Float64Frac", func(b *testing.B) {
		for _, card := range []int{1, 10} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				bs := Builder[float64]{
					Temporality: metricdata.CumulativeTemporality,
				}.BoundSum(true)
				bounds := make([]BoundMeasure[float64], card)
				ctx := context.Background()
				for i, a := range attrs {
					bounds[i] = bs.Bind(a)
					bounds[i](ctx, 0.5)
				}
				runParallelBound(b, ctx, bounds, 0.5)
			})
		}
	})

	b.Run("Bound/Int64/WithExemplarsUnsampled/Card=1", func(b *testing.B) {
		attrs := makeSyncCounterAttrSets(1)
		bs := Builder[int64]{
			Temporality:   metricdata.CumulativeTemporality,
			ReservoirFunc: exemplarReservoirFunc[int64](),
		}.BoundSum(true)
		bound := bs.Bind(attrs[0])
		ctx := context.Background()
		bound(ctx, 1)
		runParallelBound(b, ctx, []BoundMeasure[int64]{bound}, 1)
	})

	b.Run("Bound/Int64/WithExemplarsSampled/Card=1", func(b *testing.B) {
		attrs := makeSyncCounterAttrSets(1)
		bs := Builder[int64]{
			Temporality:   metricdata.CumulativeTemporality,
			ReservoirFunc: exemplarReservoirFunc[int64](),
		}.BoundSum(true)
		bound := bs.Bind(attrs[0])
		ctx := sampledContext()
		bound(ctx, 1)
		runParallelBound(b, ctx, []BoundMeasure[int64]{bound}, 1)
	})

	b.Run("Collect/Int64", func(b *testing.B) {
		for _, card := range []int{1, 10, 1000, 10000} {
			b.Run(fmt.Sprintf("Card=%d", card), func(b *testing.B) {
				attrs := makeSyncCounterAttrSets(card)
				in, out := Builder[int64]{
					Temporality: metricdata.CumulativeTemporality,
				}.Sum(true)
				ctx := context.Background()
				for _, a := range attrs {
					in(ctx, 1, a)
				}
				var agg metricdata.Aggregation
				out(&agg) // warm destination slice
				b.ResetTimer()
				for range b.N {
					out(&agg)
				}
			})
		}
	})
}
