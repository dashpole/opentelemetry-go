// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build go1.28 && counterrealloc

package aggregate

import "sync"

const (
	syncCounterResettableMode = "counterrealloc"
	syncCounterDiffActive     = false
	syncCounterReallocActive  = true
)

type resettableCounter[N int64 | float64] struct {
	c sync.Counter[N]
}

func (n *resettableCounter[N]) add(value N) {
	n.c.Add(value)
}

func (n *resettableCounter[N]) load() N {
	return n.c.Value()
}

func (n *resettableCounter[N]) reset() {
	n.c = sync.Counter[N]{}
}

func (n *resettableCounter[N]) loadAndReset() N {
	v := n.c.Value()
	n.c = sync.Counter[N]{}
	return v
}

type resettableUint64Counter struct {
	c sync.Counter[uint64]
}

func (n *resettableUint64Counter) Add(delta uint64) {
	n.c.Add(delta)
}

func (n *resettableUint64Counter) Load() uint64 {
	return n.c.Value()
}

func (n *resettableUint64Counter) reset() {
	n.c = sync.Counter[uint64]{}
}

func (n *resettableUint64Counter) loadAndReset() uint64 {
	v := n.c.Value()
	n.c = sync.Counter[uint64]{}
	return v
}
