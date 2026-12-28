// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build go1.28 && counterrealloc

package aggregate

import "sync"

type reallocOnlyCounter[N int64 | float64] struct {
	c sync.Counter[N]
}

func (n *reallocOnlyCounter[N]) add(value N) {
	n.c.Add(value)
}

func (n *reallocOnlyCounter[N]) load() N {
	return n.c.Value()
}

func (n *reallocOnlyCounter[N]) reset() {
	n.c = sync.Counter[N]{}
}

type reallocOnlyUint64Counter struct {
	c sync.Counter[uint64]
}

func (n *reallocOnlyUint64Counter) Add(delta uint64) {
	n.c.Add(delta)
}

func (n *reallocOnlyUint64Counter) Load() uint64 {
	return n.c.Value()
}

func (n *reallocOnlyUint64Counter) reset() {
	n.c = sync.Counter[uint64]{}
}
