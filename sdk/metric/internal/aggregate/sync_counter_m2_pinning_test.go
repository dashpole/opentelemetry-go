// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build go1.28

package aggregate

import (
	"runtime"
	"sync"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
)

func TestCounterBlockPinning(t *testing.T) {
	const (
		numSlabs       = 10000
		countersPerSlb = 8
	)
	procs := runtime.GOMAXPROCS(0)

	// 1. Contiguous baseline: 10,000 long-lived counters packed 8 per slab.
	runtime.GC()
	runtime.GC()
	var b1 runtime.MemStats
	runtime.ReadMemStats(&b1)

	contig := make([]*sync.Counter[int64], numSlabs)
	for i := range numSlabs {
		c := new(sync.Counter[int64])
		c.Add(1)
		contig[i] = c
	}

	runtime.GC()
	runtime.GC()
	var a1 runtime.MemStats
	runtime.ReadMemStats(&a1)

	contigAlloc := int64(a1.HeapAlloc) - int64(b1.HeapAlloc)
	contigInuse := int64(a1.HeapInuse) - int64(b1.HeapInuse)
	contigPer := float64(contigAlloc) / float64(numSlabs)
	runtime.KeepAlive(contig)
	contig = nil

	// 2. Interleaved pinning: 1 long-lived + 7 short-lived per slab.
	// Dropping the 7 short-lived counters frees their stripeArrs, but the 1
	// surviving counter pins the entire 8-slot counterBlocks slab.
	runtime.GC()
	runtime.GC()
	var b2 runtime.MemStats
	runtime.ReadMemStats(&b2)

	kept := make([]*sync.Counter[int64], numSlabs)
	for i := range numSlabs {
		live := new(sync.Counter[int64])
		live.Add(1)
		kept[i] = live
		for range countersPerSlb - 1 {
			ephemeral := new(sync.Counter[int64])
			ephemeral.Add(1)
		}
	}

	runtime.GC()
	runtime.GC()
	var a2 runtime.MemStats
	runtime.ReadMemStats(&a2)

	interAlloc := int64(a2.HeapAlloc) - int64(b2.HeapAlloc)
	interInuse := int64(a2.HeapInuse) - int64(b2.HeapInuse)
	interPer := float64(interAlloc) / float64(numSlabs)
	runtime.KeepAlive(kept)

	// Subtract fixed per-counter struct (24 B) + stripeArr (8*P B) + pointer slice (8 B)
	// to estimate the retained slab bytes per surviving counter.
	fixedPerCounter := float64(int(unsafe.Sizeof(sync.Counter[int64]{})) + 8*procs + 8)
	contigSlabEst := contigPer - fixedPerCounter
	interSlabEst := interPer - fixedPerCounter
	rawRatio := interPer / contigPer
	slabRatio := interSlabEst / contigSlabEst

	t.Logf(
		"GOMAXPROCS=%d num_slabs=%d contig_alloc=%.1f B/ctr (inuse=%.1f) interleaved_alloc=%.1f B/ctr (inuse=%.1f) raw_ratio=%.2fx est_slab_contig=%.1f B est_slab_interleaved=%.1f B slab_ratio=%.2fx",
		procs,
		numSlabs,
		contigPer,
		float64(contigInuse)/float64(numSlabs),
		interPer,
		float64(interInuse)/float64(numSlabs),
		rawRatio,
		contigSlabEst,
		interSlabEst,
		slabRatio,
	)

	if procs >= 4 {
		require.Greater(t, rawRatio, 2.5, "expected significant slab pinning amplification")
		require.Greater(t, slabRatio, 5.0, "expected ~8x slab retention ratio")
	}
}
