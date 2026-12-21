package metadataexporter

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"
)

func newTestInMemoryCache(t *testing.T, opts InMemoryKeyCacheOptions) *InMemoryKeyCache {
	t.Helper()
	if opts.TracesFingerprintCacheTTL == 0 {
		opts.TracesFingerprintCacheTTL = time.Minute
	}
	if opts.MetricsFingerprintCacheTTL == 0 {
		opts.MetricsFingerprintCacheTTL = time.Minute
	}
	if opts.LogsFingerprintCacheTTL == 0 {
		opts.LogsFingerprintCacheTTL = time.Minute
	}
	if opts.Logger == nil {
		opts.Logger = zap.NewNop()
	}
	cache, err := NewInMemoryKeyCache(opts)
	require.NoError(t, err)
	require.NotNil(t, cache)
	t.Cleanup(func() { _ = cache.Close(context.Background()) })
	return cache
}

// The per-resource cardinality limit has to fire for logs once the resource is
// full. With a whole-batch rejection the cache stalled just below the limit, so
// the limit was never reported and the exporter kept writing rows for
// fingerprints that were never cached.
func TestLogsCardinalityLimitTrips(t *testing.T) {
	const (
		limit      = 2048
		batchSize  = 37
		batchCount = 200
	)
	cache := newTestInMemoryCache(t, InMemoryKeyCacheOptions{
		MaxTracesResourceFp:             100,
		MaxLogsResourceFp:               100,
		MaxTracesCardinalityPerResource: limit,
		MaxLogsCardinalityPerResource:   limit,
	})
	ctx := context.Background()
	const resourceFp = uint64(42)

	next, rowsWritten, rejected, trippedAt := uint64(0), 0, 0, -1
	for batch := 0; batch < batchCount; batch++ {
		if cache.CardinalityLimitExceeded(ctx, resourceFp, pipeline.SignalLogs) {
			trippedAt = batch
			break
		}
		fps := make([]uint64, batchSize)
		for i := range fps {
			fps[i] = next
			next++
		}
		if err := cache.AddAttrsToResource(ctx, resourceFp, fps, pipeline.SignalLogs); err != nil {
			rejected++
		}
		rowsWritten += batchSize
	}

	if trippedAt >= 0 {
		t.Logf("limit tripped at batch %d after %d rows (%d adds rejected)", trippedAt, rowsWritten, rejected)
	}
	require.NotEqual(t, -1, trippedAt,
		"cardinality limit of %d never tripped for logs after %d batches of %d: %d rows written, %d adds rejected",
		limit, batchCount, batchSize, rowsWritten, rejected)
	assert.LessOrEqual(t, rowsWritten, limit+batchSize,
		"the limit should stop writes within one batch of the limit")
}

// CardinalityLimitExceeded and CardinalityLimitExceededMulti have to compare
// against the limit of the signal they are asked about, not the traces limit.
func TestCardinalityLimitUsesPerSignalLimit(t *testing.T) {
	cache := newTestInMemoryCache(t, InMemoryKeyCacheOptions{
		MaxTracesResourceFp:             10,
		MaxLogsResourceFp:               10,
		MaxTracesCardinalityPerResource: 1000,
		MaxLogsCardinalityPerResource:   10,
	})
	ctx := context.Background()

	fps := make([]uint64, 10)
	for i := range fps {
		fps[i] = uint64(i)
	}
	require.NoError(t, cache.AddAttrsToResource(ctx, 7, fps, pipeline.SignalLogs))

	assert.True(t, cache.CardinalityLimitExceeded(ctx, 7, pipeline.SignalLogs),
		"logs resource is at its limit of 10 but the check reads the traces limit of 1000")

	multi, err := cache.CardinalityLimitExceededMulti(ctx, []uint64{7}, pipeline.SignalLogs)
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, multi, "CardinalityLimitExceededMulti should use the logs limit")

	assert.False(t, cache.CardinalityLimitExceeded(ctx, 7, pipeline.SignalTraces),
		"the same fingerprint is a different resource in another signal")
}

// ResourcesLimitExceeded has to count the resources of the signal it is asked
// about against that signal's resource limit.
func TestResourcesLimitUsesPerSignalLimit(t *testing.T) {
	cache := newTestInMemoryCache(t, InMemoryKeyCacheOptions{
		MaxTracesResourceFp:             1000,
		MaxLogsResourceFp:               2,
		MaxTracesCardinalityPerResource: 100,
		MaxLogsCardinalityPerResource:   100,
	})
	ctx := context.Background()

	require.NoError(t, cache.AddAttrsToResource(ctx, 1, []uint64{11}, pipeline.SignalLogs))
	assert.False(t, cache.ResourcesLimitExceeded(ctx, pipeline.SignalLogs))
	require.NoError(t, cache.AddAttrsToResource(ctx, 2, []uint64{22}, pipeline.SignalLogs))

	assert.True(t, cache.ResourcesLimitExceeded(ctx, pipeline.SignalLogs),
		"two logs resources reach the logs resource limit of 2")
	assert.False(t, cache.ResourcesLimitExceeded(ctx, pipeline.SignalTraces),
		"the traces cache is empty and its limit is 1000")
}

// TotalCardinalityLimitExceeded has to sum the cache of the signal it is asked
// about and compare against that signal's total cardinality limit.
func TestTotalCardinalityLimitUsesPerSignalLimit(t *testing.T) {
	cache := newTestInMemoryCache(t, InMemoryKeyCacheOptions{
		MaxTracesResourceFp:             10,
		MaxLogsResourceFp:               10,
		MaxTracesCardinalityPerResource: 1000,
		MaxLogsCardinalityPerResource:   1000,
		TracesMaxTotalCardinality:       1000,
		LogsMaxTotalCardinality:         4,
	})
	ctx := context.Background()

	require.NoError(t, cache.AddAttrsToResource(ctx, 1, []uint64{11, 12}, pipeline.SignalLogs))
	assert.False(t, cache.TotalCardinalityLimitExceeded(ctx, pipeline.SignalLogs))
	require.NoError(t, cache.AddAttrsToResource(ctx, 2, []uint64{21, 22}, pipeline.SignalLogs))

	assert.True(t, cache.TotalCardinalityLimitExceeded(ctx, pipeline.SignalLogs),
		"four logs attribute fingerprints reach the logs total limit of 4")
	assert.False(t, cache.TotalCardinalityLimitExceeded(ctx, pipeline.SignalTraces),
		"the traces cache is empty")
}
