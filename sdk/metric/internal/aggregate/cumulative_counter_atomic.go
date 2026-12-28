// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !go1.28 || !synccounter

package aggregate

const syncCounterCumulativeActive = false

type cumulativeCounter[N int64 | float64] struct {
	atomicCounter[N]
}
