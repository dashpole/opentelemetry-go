// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !go1.28 || !counterrealloc

package aggregate

import "sync/atomic"

type reallocOnlyCounter[N int64 | float64] struct {
	c atomicCounter[N]
}

func (n *reallocOnlyCounter[N]) add(value N) {
	n.c.add(value)
}

func (n *reallocOnlyCounter[N]) load() N {
	return n.c.load()
}

func (n *reallocOnlyCounter[N]) reset() {
	n.c.reset()
}

type reallocOnlyUint64Counter struct {
	c atomic.Uint64
}

func (n *reallocOnlyUint64Counter) Add(delta uint64) {
	n.c.Add(delta)
}

func (n *reallocOnlyUint64Counter) Load() uint64 {
	return n.c.Load()
}

func (n *reallocOnlyUint64Counter) reset() {
	n.c.Store(0)
}
