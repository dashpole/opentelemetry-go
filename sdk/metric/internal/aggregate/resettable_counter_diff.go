// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build go1.28 && counterdiff && !counterrealloc

package aggregate

import "sync"

const (
	syncCounterResettableMode = "counterdiff"
	syncCounterDiffActive     = true
	syncCounterReallocActive  = false
)

type resettableCounter[N int64 | float64] struct {
	c    sync.Counter[N]
	prev N
}

func (n *resettableCounter[N]) add(value N) {
	n.c.Add(value)
}

func (n *resettableCounter[N]) load() N {
	return n.c.Value() - n.prev
}

func (n *resettableCounter[N]) reset() {
	n.prev = n.c.Value()
}

func (n *resettableCounter[N]) loadAndReset() N {
	cur := n.c.Value()
	delta := cur - n.prev
	n.prev = cur
	return delta
}

type resettableUint64Counter struct {
	c    sync.Counter[uint64]
	prev uint64
}

func (n *resettableUint64Counter) Add(delta uint64) {
	n.c.Add(delta)
}

func (n *resettableUint64Counter) Load() uint64 {
	return n.c.Value() - n.prev
}

func (n *resettableUint64Counter) reset() {
	n.prev = n.c.Value()
}

func (n *resettableUint64Counter) loadAndReset() uint64 {
	cur := n.c.Value()
	delta := cur - n.prev
	n.prev = cur
	return delta
}
