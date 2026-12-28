// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !go1.28 || (!counterdiff && !counterrealloc)

package aggregate

import "sync/atomic"

const (
	syncCounterResettableMode = "atomic"
	syncCounterDiffActive     = false
	syncCounterReallocActive  = false
)

type resettableCounter[N int64 | float64] struct {
	c atomicCounter[N]
}

func (n *resettableCounter[N]) add(value N) {
	n.c.add(value)
}

func (n *resettableCounter[N]) load() N {
	return n.c.load()
}

func (n *resettableCounter[N]) reset() {
	n.c.reset()
}

func (n *resettableCounter[N]) loadAndReset() N {
	v := n.c.load()
	n.c.reset()
	return v
}

type resettableUint64Counter struct {
	c atomic.Uint64
}

func (n *resettableUint64Counter) Add(delta uint64) {
	n.c.Add(delta)
}

func (n *resettableUint64Counter) Load() uint64 {
	return n.c.Load()
}

func (n *resettableUint64Counter) reset() {
	n.c.Store(0)
}

func (n *resettableUint64Counter) loadAndReset() uint64 {
	v := n.c.Load()
	n.c.Store(0)
	return v
}
