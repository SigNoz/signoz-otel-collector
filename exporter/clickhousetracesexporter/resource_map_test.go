package clickhousetracesexporter

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/column"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/goccy/go-json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/zap"
)

type indexTestConn struct {
	driver.Conn
	batches chan *indexTestBatch
}

func (c *indexTestConn) PrepareBatch(context.Context, string, ...driver.PrepareBatchOption) (driver.Batch, error) {
	b := &indexTestBatch{}
	c.batches <- b
	return b, nil
}

type indexTestBatch struct {
	driver.Batch
	rows [][]any
}

func (b *indexTestBatch) Append(args ...any) error {
	b.rows = append(b.rows, args)
	return nil
}

func (*indexTestBatch) Send() error  { return nil }
func (*indexTestBatch) Abort() error { return nil }
func (*indexTestBatch) Close() error { return nil }

func TestWriteIndexBatchV3ResourceOrder(t *testing.T) {
	wide := make(map[string]string)
	for i := range 128 {
		wide[fmt.Sprintf("key.%03d", i)] = fmt.Sprint(127 - i)
	}
	inputs := []map[string]string{
		nil, {}, {"service.name": "api"},
		{"東京": "β", "a": "same", "z": "same", "env.name": ""},
		{"z": "new", "env.name": "qa", "a": "á", "東京": "🙂"},
		{"z": "new", "env.name": "qa", "a": "á", "é": ""},
		wide,
		{"東京": "β", "z": "same", "a": "same", "env.name": ""},
	}
	// Exercise a cache slot collision in both directions, with keys that
	// move to different positions when the larger map is sorted.
	collision := maps.Clone(inputs[3])
	for i := range len(resourceKeyCache{}) {
		collision[fmt.Sprintf("extra.%02d", i)] = fmt.Sprint(i)
	}
	inputs = append(inputs, collision, inputs[3])

	var spans []*SpanV3
	for _, m := range inputs {
		spans = append(spans, &SpanV3{FingerPrint: "shared", ResourcesString: maps.Clone(m)})
	}

	res := pcommon.NewResource()
	res.Attributes().PutEmptyMap("cloud").PutStr("region", "west")
	res.Attributes().PutStr("signoz.workspace.internal.test", "excluded")
	span, err := newStructuredSpanV3(0, "shared", ptrace.NewSpan(), "api", res, pcommon.NewInstrumentationScope(), storageConfig{}, nil)
	require.NoError(t, err)
	inputs = append(inputs, map[string]string{"cloud.region": "west", "signoz.workspace.internal.test": "excluded"})
	spans = append(spans, span)
	before, err := json.Marshal(span)
	require.NoError(t, err)
	require.Contains(t, string(before), "cloud.region")
	require.NotContains(t, string(before), "excluded")

	const workers = 4
	db := &indexTestConn{batches: make(chan *indexTestBatch, workers)}
	w := &SpanWriter{db: db, logger: zap.NewNop(), durationHistogram: noop.Float64Histogram{}}
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			assert.NoError(t, w.writeIndexBatchV3(t.Context(), spans))
		})
	}
	wg.Wait()
	close(db.batches)
	require.Len(t, db.batches, workers)
	for batch := range db.batches {
		require.Len(t, batch.rows, len(inputs))
		for i, want := range inputs {
			row := batch.rows[i]
			require.Equal(t, "shared", row[1])
			require.Equal(t, want, row[21], "resource JSON input")
			require.Equal(t, want, spans[i].ResourcesString)
			if len(want) < 2 {
				require.Equal(t, want, row[20])
				continue
			}

			// Inspect after the whole batch to catch changes to a previous row's keys.
			ordered, ok := row[20].(column.IterableOrderedMap)
			require.True(t, ok, "resources_string must preserve key order")
			first, second := ordered.Iterator(), ordered.Iterator()
			for _, key := range slices.Sorted(maps.Keys(want)) {
				for _, it := range []column.MapIterator{first, second} {
					require.True(t, it.Next())
					require.Equal(t, key, it.Key())
					require.Equal(t, want[key], it.Value())
				}
			}
			require.False(t, first.Next())
			require.False(t, second.Next())
		}
	}
	after, err := json.Marshal(span)
	require.NoError(t, err)
	require.Equal(t, before, after, "billable span bytes")
}

func BenchmarkResourceMapAppend(b *testing.B) {
	const batchSize = 1024
	for _, workload := range []string{"repeated", "mixed", "churn", "familyChurn"} {
		rows := make([]map[string]string, batchSize)
		for i := range rows {
			n := 20
			if workload == "mixed" || workload == "familyChurn" {
				n = [...]int{4, 12, 20, 40}[i%4]
			}
			row := make(map[string]string, n)
			for j := range n {
				key := fmt.Sprintf("resource.key.%02d", j)
				if workload == "churn" && j == n-1 {
					key = fmt.Sprintf("variant.%d", i)
				}
				if workload == "familyChurn" && j >= 20 {
					key = fmt.Sprintf("resource.family.%d.%02d", i%13, j)
				}
				row[key] = fmt.Sprintf("value-%d-%d", i, j)
			}
			rows[i] = row
		}
		for _, mode := range []string{"native", "ordered"} {
			b.Run(workload+"/"+mode, func(b *testing.B) {
				col, err := column.Type("Map(LowCardinality(String), String)").Column("resources_string", &column.ServerContext{})
				require.NoError(b, err)
				var cache resourceKeyCache
				i := 0
				b.ReportAllocs()
				for b.Loop() {
					if i == batchSize {
						col.Reset()
						cache = resourceKeyCache{}
						i = 0
					}
					var arg any = rows[i]
					if mode == "ordered" {
						arg = cache.ordered(rows[i])
					}
					if err := col.AppendRow(arg); err != nil {
						b.Fatal(err)
					}
					i++
				}
			})
		}
	}
}
