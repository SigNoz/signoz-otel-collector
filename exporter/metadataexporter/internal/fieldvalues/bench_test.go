package fieldvalues

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SigNoz/signoz-otel-collector/pkg/timebucketedset"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/exporter/metadataexporter/internal/fieldvaluestest"
)

// countingWriter counts rows and keeps none, so a benchmark measures the
// writer and not the memory of the rows.
type countingWriter struct {
	mu   sync.Mutex
	rows int
}

func (w *countingWriter) writeKeys(context.Context, []fieldKey, time.Time) error {
	return nil
}

func (w *countingWriter) write(_ context.Context, rows []row) error {
	w.mu.Lock()
	w.rows += len(rows)
	w.mu.Unlock()
	return nil
}

func newBenchWriter(b testing.TB, signal pipeline.Signal) (*Writer, *countingWriter) {
	b.Helper()
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Cache.MaxBytes = 64 << 20
	tel, err := newTelemetry(componenttest.NewNopTelemetrySettings(), signal.String())
	require.NoError(b, err)
	cw := &countingWriter{}
	w := newWriter(cfg, Settings{Signal: signal, Logger: zap.NewNop(), Telemetry: componenttest.NewNopTelemetrySettings()}, cw, tel)
	require.NoError(b, w.allocate())
	// The cache keeps its memory outside the Go heap until Shutdown.
	b.Cleanup(func() { _ = w.Shutdown() })
	w.now = func() time.Time { return testDay }
	return w, cw
}

// BenchmarkWriteLogsSteadyState writes batches whose sets and values the day
// cache mostly knows, as on a running collector.
func BenchmarkWriteLogsSteadyState(b *testing.B) {
	w, cw := newBenchWriter(b, pipeline.SignalLogs)
	gen := fieldvaluestest.NewGenerator(1, testDay)
	batches := make([]plog.Logs, 64)
	for i := range batches {
		batches[i] = gen.Logs(1000)
	}
	for _, ld := range batches {
		_ = w.WriteLogs(context.Background(), ld)
	}
	// The keys loop of a running writer inserts the keys that wait.
	w.flushKeys(context.Background(), keysFlushTimeout)
	cw.rows = 0
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = w.WriteLogs(context.Background(), batches[i%len(batches)])
		// The keys loop of a running writer inserts the keys that wait.
		if i%64 == 0 {
			w.flushKeys(context.Background(), keysFlushTimeout)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*1000), "ns/record")
	b.ReportMetric(float64(cw.rows)/float64(b.N*1000), "rows/record")
}

// BenchmarkWriteLogsNewData writes fresh batches: every batch has new user and
// request ids, and new sets until the resources reach their limits.
func BenchmarkWriteLogsNewData(b *testing.B) {
	w, cw := newBenchWriter(b, pipeline.SignalLogs)
	gen := fieldvaluestest.NewGenerator(2, testDay)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ld := gen.Logs(1000)
		b.StartTimer()
		_ = w.WriteLogs(context.Background(), ld)
		// The keys loop of a running writer inserts the keys that wait.
		if i%64 == 0 {
			w.flushKeys(context.Background(), keysFlushTimeout)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*1000), "ns/record")
	b.ReportMetric(float64(cw.rows)/float64(b.N*1000), "rows/record")
}

func BenchmarkWriteTracesNewData(b *testing.B) {
	w, cw := newBenchWriter(b, pipeline.SignalTraces)
	gen := fieldvaluestest.NewGenerator(3, testDay)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		td := gen.Traces(1000)
		b.StartTimer()
		_ = w.WriteTraces(context.Background(), td)
		// The keys loop of a running writer inserts the keys that wait.
		if i%64 == 0 {
			w.flushKeys(context.Background(), keysFlushTimeout)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*1000), "ns/span")
	b.ReportMetric(float64(cw.rows)/float64(b.N*1000), "rows/span")
}

func BenchmarkWriteMetricsNewData(b *testing.B) {
	w, cw := newBenchWriter(b, pipeline.SignalMetrics)
	gen := fieldvaluestest.NewGenerator(4, testDay)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		md := gen.Metrics(1000)
		b.StartTimer()
		_ = w.WriteMetrics(context.Background(), md)
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*1000), "ns/point")
	b.ReportMetric(float64(cw.rows)/float64(b.N*1000), "rows/point")
}

func BenchmarkKeyCache(b *testing.B) {
	c, err := newKeyCache(24*time.Hour, timebucketedset.Config{MaxBuckets: cacheBuckets, MaxBucketSize: 32 << 20, PreWriteWindow: time.Hour}, 0.1, componenttest.NewNopTelemetrySettings())
	require.NoError(b, err)
	b.Cleanup(c.shutdown)
	window, now := uint64(20000)*dayMillis, uint64(20000)*dayMillis+1000
	c.rotate(window)
	c.plan(1, window, now)
	keys := make(map[uint64]cacheClass, 1<<20)
	for i := 0; i < 1<<20; i++ {
		keys[mix64(uint64(i)+1)] = classExact
	}
	b.Run("apply", func(b *testing.B) {
		batch := make(map[uint64]cacheClass, 1000)
		for i := 0; i < b.N; i++ {
			batch[mix64(uint64(i)+1)] = classExact
			if len(batch) == 1000 {
				c.apply(window, batch, nil)
				clear(batch)
			}
		}
	})
	c.apply(window, keys, nil)
	b.Run("plan", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			c.plan(mix64(uint64(i%(1<<20))+1), window, now)
		}
	})
}

// Batches pushed at the same time must not race, and must not pass the room
// of the window cache together.
func TestConcurrentPushes(t *testing.T) {
	w, cw := newBenchWriter(t, pipeline.SignalLogs)
	w.state.cache.limit = [2]int{5000, 500}
	var batches []plog.Logs
	gen := fieldvaluestest.NewGenerator(5, testDay)
	for i := 0; i < 32; i++ {
		batches = append(batches, gen.Logs(200))
	}
	var wg sync.WaitGroup
	for _, ld := range batches {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = w.WriteLogs(context.Background(), ld)
		}()
	}
	wg.Wait()
	assert.Positive(t, cw.rows)
	assert.LessOrEqual(t, w.state.cache.used[classExact], 5000)
	assert.LessOrEqual(t, w.state.cache.used[classReserve], 500)
	assert.Equal(t, [2]int{0, 0}, w.state.inflight)
	assert.Zero(t, w.state.inflightAhead)
}

// BenchmarkWriteCorrelatedNewData is BenchmarkWrite*NewData with correlated
// fields, closer to real data.
func BenchmarkWriteCorrelatedNewData(b *testing.B) {
	for _, signal := range []pipeline.Signal{pipeline.SignalLogs, pipeline.SignalTraces, pipeline.SignalMetrics} {
		b.Run(signal.String(), func(b *testing.B) {
			w, cw := newBenchWriter(b, signal)
			gen := fieldvaluestest.NewGenerator(6, testDay)
			gen.Correlated = true
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				var push func() error
				switch signal {
				case pipeline.SignalLogs:
					ld := gen.Logs(1000)
					push = func() error { return w.WriteLogs(context.Background(), ld) }
				case pipeline.SignalTraces:
					td := gen.Traces(1000)
					push = func() error { return w.WriteTraces(context.Background(), td) }
				default:
					md := gen.Metrics(1000)
					push = func() error { return w.WriteMetrics(context.Background(), md) }
				}
				b.StartTimer()
				_ = push()
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*1000), "ns/item")
			b.ReportMetric(float64(cw.rows)/float64(b.N*1000), "rows/item")
		})
	}
}
