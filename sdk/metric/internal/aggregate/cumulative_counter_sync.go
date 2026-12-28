// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build go1.28 && synccounter

package aggregate

import "sync"

const syncCounterCumulativeActive = true

type cumulativeCounter[N int64 | float64] struct {
	c sync.Counter[N]
}

func (n *cumulativeCounter[N]) add(value N) {
	n.c.Add(value)
}

func (n *cumulativeCounter[N]) load() N {
	return n.c.Value()
}
