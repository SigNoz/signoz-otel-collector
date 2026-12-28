package clickhouselogsexporter

import (
	"context"
	"errors"
	"log"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	driver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/DATA-DOG/go-sqlmock"
	cmock "github.com/SigNoz/clickhouse-go-mock"
	"github.com/SigNoz/signoz-otel-collector/constants"
	"github.com/SigNoz/signoz-otel-collector/pkg/changes"
	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/plogsgen"
	"github.com/SigNoz/signoz-otel-collector/usage"
	"github.com/SigNoz/signoz-otel-collector/utils"
	"github.com/goccy/go-json"
	"github.com/google/uuid"
	"github.com/jellydator/ttlcache/v3"
	"github.com/segmentio/ksuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opencensus.io/stats/view"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/SigNoz/signoz-otel-collector/exporter/clickhouselogsexporter/internal/metadata"
)

func eventually(t *testing.T, f func() bool) {
	assert.Eventually(t, f, 10*time.Second, 100*time.Millisecond)
}

func testOptions(t *testing.T) []LogExporterOption {
	// keys cache is used to avoid duplicate inserts for the same attribute key.
	keysCache := ttlcache.New(
		ttlcache.WithTTL[string, struct{}](240*time.Minute),
		ttlcache.WithCapacity[string, struct{}](50000),
		ttlcache.WithDisableTouchOnHit[string, struct{}](),
	)
	go keysCache.Start()

	// resource fingerprint cache is used to avoid duplicate inserts for the same resource fingerprint.
	// the ttl is set to the same as the bucket rounded value i.e 1800 seconds.
	// if a resource fingerprint is seen in the bucket already, skip inserting it again.
	rfCache := ttlcache.New(
		ttlcache.WithTTL[string, struct{}](distributedLogsResourceV2Seconds*time.Second),
		ttlcache.WithDisableTouchOnHit[string, struct{}](),
		ttlcache.WithCapacity[string, struct{}](100000),
	)
	go rfCache.Start()

	t.Cleanup(func() {
		keysCache.Stop()
		rfCache.Stop()
	})

	return []LogExporterOption{
		WithLogger(zap.NewNop()),
		WithMeter(noop.NewMeterProvider().Meter(metadata.ScopeName)),
		WithKeysCache(keysCache),
		WithRFCache(rfCache),
	}
}

// setupTestExporter creates a new exporter with mock ClickHouse client for testing
func setupTestExporter(t *testing.T, mock driver.Conn) *clickhouseLogsExporter {
	opts := testOptions(t)
	opts = append(opts, WithClickHouseClient(mock))
	id := uuid.New()
	opts = append(opts, WithNewUsageCollector(id, mock))

	cfg := &Config{
		DSN: "clickhouse://localhost:9000/test",
		AttributesLimits: AttributesLimits{
			FetchKeysInterval: 2 * time.Second,
			MaxDistinctValues: 25000,
		},
	}

	require.NoError(t, cfg.Validate())

	exporter, err := newExporter(
		exporter.Settings{},
		cfg,
		opts...,
	)

	if err != nil {
		t.Fatalf("failed to create exporter: %v", err)
	}

	return exporter
}

func TestExporterInit(t *testing.T) {
	mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
	if err != nil {
		log.Fatalf("an error '%s' was not expected when opening a stub database connection", err)
	}

	cols := make([]cmock.ColumnType, 0)
	cols = append(cols, cmock.ColumnType{Name: "tag_key", Type: "String"})
	cols = append(cols, cmock.ColumnType{Name: "tag_type", Type: "String"})
	cols = append(cols, cmock.ColumnType{Name: "tag_data_type", Type: "String"})
	cols = append(cols, cmock.ColumnType{Name: "string_count", Type: "UInt64"})
	cols = append(cols, cmock.ColumnType{Name: "number_count", Type: "UInt64"})

	rows := cmock.NewRows(cols, [][]interface{}{{"key1", "string", "string", 2, 1}, {"key2", "number", "number", 1, 2}})

	mock.ExpectSelect(".*SETTINGS max_threads = 2").WillReturnRows(rows)
	mock.ExpectClose()

	exporter := setupTestExporter(t, mock)
	err = exporter.Start(context.Background(), nil)
	assert.Nil(t, err)

	err = exporter.Shutdown(context.Background())
	assert.Nil(t, err)

	eventually(t, func() bool {
		return mock.ExpectationsWereMet() == nil
	})
}

func TestExporterPushLogsData(t *testing.T) {
	mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
	if err != nil {
		log.Fatalf("an error '%s' was not expected when opening a stub database connection", err)
	}

	// expect prepare batch for 5 tables
	tagStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_tag_attributes_v2")
	attributeKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_attribute_keys")
	resourceKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_resource_keys")
	logsStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2.*")
	logsResourceStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2_resource.*")

	tagStatementV2.ExpectAppend()
	tagStatementV2.ExpectSend()
	attributeKeysStmt.ExpectAppend()
	attributeKeysStmt.ExpectSend()
	resourceKeysStmt.ExpectAppend()
	resourceKeysStmt.ExpectSend()
	logsStatementV2.ExpectAppend()
	logsStatementV2.ExpectSend()
	logsResourceStatementV2.ExpectAppend()
	logsResourceStatementV2.ExpectSend()

	// make sure usage is inserted on shutdown
	mock.ExpectExec(".*insert into signoz_logs.distributed_usage.*").WithArgs()
	mock.ExpectClose()

	exporter := setupTestExporter(t, mock)

	logs := plogsgen.Generate()
	large := strings.Repeat("x", 10000)
	resourceLogs := logs.ResourceLogs().At(0)
	resourceLogs.SetSchemaUrl(large)
	resourceLogs.Resource().SetDroppedAttributesCount(7)
	scopeLogs := resourceLogs.ScopeLogs().At(0)
	scopeLogs.SetSchemaUrl(large)
	scopeLogs.Scope().SetName(large)
	scopeLogs.Scope().SetVersion(large)
	scopeLogs.Scope().Attributes().PutStr("scope.attribute", large)
	scopeLogs.Scope().SetDroppedAttributesCount(7)
	record := scopeLogs.LogRecords().At(0)
	record.SetSeverityText(large)
	record.SetSeverityNumber(plog.SeverityNumberFatal4)
	record.SetEventName(large)
	record.SetTraceID(pcommon.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	record.SetSpanID(pcommon.SpanID{1, 2, 3, 4, 5, 6, 7, 8})
	record.SetFlags(plog.DefaultLogRecordFlags.WithIsSampled(true))
	record.SetDroppedAttributesCount(7)

	err = exporter.pushLogsData(context.Background(), logs)
	if err != nil {
		t.Fatalf("failed to push logs data: %v", err)
	}

	eventually(t, func() bool {
		rows, err := view.RetrieveData(SigNozLogsCount)
		return err == nil && len(rows) > 0
	})

	// Only body "This is a test log record" (25) + attributes {} (2) + resource {"resource.0":"resource"} (25) count.
	var size float64
	rows, err := view.RetrieveData(SigNozLogsBytes)
	require.NoError(t, err)
	for _, row := range rows {
		for _, tg := range row.Tags {
			if tg.Key == usage.TagExporterIdKey && tg.Value == exporter.id.String() {
				size += row.Data.(*view.SumData).Value
			}
		}
	}
	assert.Equal(t, float64(25+2+25), size)

	err = exporter.Shutdown(context.Background())
	assert.Nil(t, err)

	eventually(t, func() bool {
		return mock.ExpectationsWereMet() == nil
	})
}

func TestExporterPushLogsDataBilledSize(t *testing.T) {
	testCases := []struct {
		name          string
		eventName     string
		attributes    map[string]any
		expectedBytes float64
	}{
		// body "This is a test log record" (25) + attributes {} (2) + resource {"resource.0":"resource"} (25)
		{name: "EventNameEmpty_BilledBodyAttrsResource", eventName: "", expectedBytes: 25 + 2 + 25},
		{name: "EventNameSet_SameBilledSize", eventName: strings.Repeat("signoz.deployment", 100), expectedBytes: 25 + 2 + 25},
		// attributes {"v":null} (10)
		{name: "NaNAttribute_BilledAsNull", attributes: map[string]any{"v": math.NaN()}, expectedBytes: 25 + 10 + 25},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
			require.NoError(t, err)

			tagStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_tag_attributes_v2")
			attributeKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_attribute_keys")
			resourceKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_resource_keys")
			logsStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2.*")
			logsResourceStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2_resource.*")
			tagStatementV2.ExpectAppend()
			tagStatementV2.ExpectSend()
			attributeKeysStmt.ExpectAppend()
			attributeKeysStmt.ExpectSend()
			resourceKeysStmt.ExpectAppend()
			resourceKeysStmt.ExpectSend()
			logsStatementV2.ExpectAppend()
			logsStatementV2.ExpectSend()
			logsResourceStatementV2.ExpectAppend()
			logsResourceStatementV2.ExpectSend()
			mock.ExpectExec(".*insert into signoz_logs.distributed_usage.*").WithArgs()
			mock.ExpectClose()

			exporter := setupTestExporter(t, mock)
			logs := plogsgen.Generate()
			record := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
			record.SetEventName(testCase.eventName)
			require.NoError(t, record.Attributes().FromRaw(testCase.attributes))

			require.NoError(t, exporter.pushLogsData(context.Background(), logs))

			billedBytes := func() float64 {
				var size float64
				rows, err := view.RetrieveData(SigNozLogsBytes)
				if err != nil {
					return 0
				}
				for _, row := range rows {
					for _, tg := range row.Tags {
						if tg.Key == usage.TagExporterIdKey && tg.Value == exporter.id.String() {
							size += row.Data.(*view.SumData).Value
						}
					}
				}
				return size
			}
			eventually(t, func() bool { return billedBytes() > 0 })

			assert.Equal(t, testCase.expectedBytes, billedBytes())

			assert.NoError(t, exporter.Shutdown(context.Background()))
			eventually(t, func() bool { return mock.ExpectationsWereMet() == nil })
		})
	}
}

// logsRowRecorder records the args appended to the batches of the query, which the mock discards.
type logsRowRecorder struct {
	driver.Conn
	query string
	mu    sync.Mutex
	rows  [][]any
}

func (c *logsRowRecorder) PrepareBatch(ctx context.Context, query string, opts ...driver.PrepareBatchOption) (driver.Batch, error) {
	b, err := c.Conn.PrepareBatch(ctx, query, opts...)
	if err != nil || !strings.Contains(query, c.query) {
		return b, err
	}
	return &recordingBatch{Batch: b, recorder: c}, nil
}

type recordingBatch struct {
	driver.Batch
	recorder *logsRowRecorder
}

func (b *recordingBatch) Append(v ...any) error {
	b.recorder.mu.Lock()
	b.recorder.rows = append(b.recorder.rows, v)
	b.recorder.mu.Unlock()
	return b.Batch.Append(v...)
}

func TestDoFetchPromotedPaths(t *testing.T) {
	testCases := []struct {
		name                   string
		initialAttributePaths  map[string]struct{}
		bodyRows               [][]any
		attributeRows          [][]any
		attributeErr           error
		expectedBodyPaths      map[string]struct{}
		expectedAttributePaths map[string]struct{}
	}{
		{
			name:                   "BodyAndAttributePaths_BothStored",
			initialAttributePaths:  map[string]struct{}{},
			bodyRows:               [][]any{{"message"}},
			attributeRows:          [][]any{{"http.method"}, {"user.id"}},
			expectedBodyPaths:      map[string]struct{}{"message": {}},
			expectedAttributePaths: map[string]struct{}{"http.method": {}, "user.id": {}},
		},
		{
			name:                   "AttributeFetchFails_KeepsPreviousAttributePaths",
			initialAttributePaths:  map[string]struct{}{"service.version": {}},
			bodyRows:               [][]any{{"level"}},
			attributeErr:           errors.New("clickhouse unavailable"),
			expectedBodyPaths:      map[string]struct{}{"level": {}},
			expectedAttributePaths: map[string]struct{}{"service.version": {}},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
			require.NoError(t, err)

			cols := []cmock.ColumnType{{Name: "field_name", Type: "String"}}
			mock.ExpectSelect("column_name = 'body_promoted' AND field_context = 'body'").WillReturnRows(cmock.NewRows(cols, testCase.bodyRows))
			attributeSelect := mock.ExpectSelect("column_name = 'attributes_promoted' AND field_context = 'attribute'")
			if testCase.attributeErr != nil {
				attributeSelect.WillReturnError(testCase.attributeErr)
			} else {
				attributeSelect.WillReturnRows(cmock.NewRows(cols, testCase.attributeRows))
			}

			exporter := setupTestExporter(t, mock)
			exporter.promotedAttributePaths.Store(testCase.initialAttributePaths)

			exporter.doFetchPromotedPaths()

			assert.Equal(t, testCase.expectedBodyPaths, exporter.promotedPaths.Load())
			assert.Equal(t, testCase.expectedAttributePaths, exporter.promotedAttributePaths.Load())
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

type selectStartedConn struct {
	driver.Conn
	started chan struct{}
	once    sync.Once
}

func (c *selectStartedConn) Select(ctx context.Context, dest any, query string, args ...any) error {
	c.once.Do(func() { close(c.started) })
	return c.Conn.Select(ctx, dest, query, args...)
}

func TestDoFetchPromotedPathsCancelledOnClose(t *testing.T) {
	mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
	require.NoError(t, err)
	mock.ExpectSelect("column_name = 'body_promoted'").WillDelay(time.Hour)

	conn := &selectStartedConn{Conn: mock, started: make(chan struct{})}
	exporter := setupTestExporter(t, conn)
	done := make(chan struct{})
	go func() {
		exporter.doFetchPromotedPaths()
		close(done)
	}()
	<-conn.started
	exporter.cancelClose()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("promoted paths fetch not cancelled on close")
	}
}

func TestExporterPushLogsDataAttributesPromoted(t *testing.T) {
	testCases := []struct {
		name           string
		promotedPaths  map[string]struct{}
		attributes     map[string]any
		expectedColumn string
	}{
		{
			name:           "PromotedPath_OnlyPromotedAttributeWritten",
			promotedPaths:  map[string]struct{}{"http.method": {}},
			attributes:     map[string]any{"http.method": "GET", "user.id": "42"},
			expectedColumn: `{"http.method":"GET"}`,
		},
		{
			name:           "NestedPromotedPath_ExtractedByDottedPath",
			promotedPaths:  map[string]struct{}{"k8s.pod": {}},
			attributes:     map[string]any{"k8s": map[string]any{"pod": "api-0", "node": "n1"}},
			expectedColumn: `{"k8s.pod":"api-0"}`,
		},
		{
			name:           "NoPromotedPaths_EmptyObject",
			promotedPaths:  map[string]struct{}{},
			attributes:     map[string]any{"region": "us-east-1"},
			expectedColumn: "{}",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
			require.NoError(t, err)

			tagStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_tag_attributes_v2")
			attributeKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_attribute_keys")
			resourceKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_resource_keys")
			logsStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2.*")
			logsResourceStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2_resource.*")
			tagStatementV2.ExpectAppend()
			tagStatementV2.ExpectSend()
			attributeKeysStmt.ExpectAppend()
			attributeKeysStmt.ExpectSend()
			resourceKeysStmt.ExpectAppend()
			resourceKeysStmt.ExpectSend()
			logsStatementV2.ExpectAppend()
			logsStatementV2.ExpectSend()
			logsResourceStatementV2.ExpectAppend()
			logsResourceStatementV2.ExpectSend()
			mock.ExpectExec(".*insert into signoz_logs.distributed_usage.*").WithArgs()
			mock.ExpectClose()

			recorder := &logsRowRecorder{Conn: mock, query: "distributed_logs_v2 ("}
			exporter := setupTestExporter(t, recorder)
			exporter.promotedAttributePaths.Store(testCase.promotedPaths)

			logs := plogsgen.Generate()
			require.NoError(t, logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Attributes().FromRaw(testCase.attributes))

			require.NoError(t, exporter.pushLogsData(context.Background(), logs))

			recorder.mu.Lock()
			rows := recorder.rows
			recorder.mu.Unlock()
			require.Len(t, rows, 1)
			// attributes_promoted is the 18th column of insertLogsSQLTemplateV2.
			assert.Equal(t, testCase.expectedColumn, rows[0][17])

			eventually(t, func() bool {
				viewRows, err := view.RetrieveData(SigNozLogsBytes)
				if err != nil {
					return false
				}
				for _, row := range viewRows {
					for _, tg := range row.Tags {
						if tg.Key == usage.TagExporterIdKey && tg.Value == exporter.id.String() {
							return true
						}
					}
				}
				return false
			})
			assert.NoError(t, exporter.Shutdown(context.Background()))
			eventually(t, func() bool { return mock.ExpectationsWereMet() == nil })
		})
	}
}

func TestAttributesToMapSkipsOriginalBodyAttribute(t *testing.T) {
	attrs := pcommon.NewMap()
	attrs.PutStr("regular", "value")
	attrs.PutStr(constants.OriginalBodyAttributeKey, "raw body")
	attrs.PutInt("num", 1)

	for _, forceStringValues := range []bool{true, false} {
		m := attributesToMap(attrs, forceStringValues)
		_, exists := m.StringData[constants.OriginalBodyAttributeKey]
		require.False(t, exists)
		require.Equal(t, "value", m.StringData["regular"])
	}
}

func TestAttributesToMapSkipsLogIDAttribute(t *testing.T) {
	attrs := pcommon.NewMap()
	attrs.PutStr("service", "api")
	attrs.PutStr(constants.LogIDAttributeKey, "2hQnVYqTH8n0ixBGRIr8MGbGTDf")

	for _, forceStringValues := range []bool{true, false} {
		m := attributesToMap(attrs, forceStringValues)
		_, exists := m.StringData[constants.LogIDAttributeKey]
		assert.False(t, exists)
		assert.Equal(t, "api", m.StringData["service"])
	}
}

func TestLogID(t *testing.T) {
	ts := time.Date(2026, 7, 8, 9, 10, 11, 0, time.UTC)

	testCases := []struct {
		name       string
		existing   any
		expectedID string
	}{
		{name: "ExistingID_Used", existing: "2hQnVYqTH8n0ixBGRIr8MGbGTDf", expectedID: "2hQnVYqTH8n0ixBGRIr8MGbGTDf"},
		{name: "NoID_Generated"},
		{name: "EmptyID_Generated", existing: ""},
		{name: "NonStringID_Generated", existing: int64(12)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			record := plog.NewLogRecord()
			if testCase.existing != nil {
				require.NoError(t, record.Attributes().PutEmpty(constants.LogIDAttributeKey).FromRaw(testCase.existing))
			}

			id, err := logID(record, uint64(ts.UnixNano()))
			require.NoError(t, err)

			if testCase.expectedID != "" {
				assert.Equal(t, testCase.expectedID, id)
				return
			}
			parsed, err := ksuid.Parse(id)
			require.NoError(t, err)
			assert.Equal(t, ts, parsed.Time().UTC())
		})
	}
}

func TestGetResourceAttributesByte(t *testing.T) {
	tests := []struct {
		name      string
		attribute string
		pass      bool
	}{
		{
			name:      "add_signoz_resource_attribute",
			attribute: "signoz.workspace.internal.test",
			pass:      true,
		},
		{
			name:      "add_non_signoz_resource_attribute",
			attribute: "nonsignoz.internal.test",
			pass:      false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plogs := plogsgen.Generate(plogsgen.WithResourceAttributeCount(10))

			// get the base expected value
			withoutSigNozAttrs, err := getResourceAttributesByte(plogs.ResourceLogs().At(0).Resource())
			require.NoError(t, err)

			// add the provided attributeand get the actual value
			plogs.ResourceLogs().At(0).Resource().Attributes().PutStr(tc.attribute, "test")
			WithNewAttribute, err := getResourceAttributesByte(plogs.ResourceLogs().At(0).Resource())
			require.NoError(t, err)

			if tc.pass {
				assert.Equal(t, withoutSigNozAttrs, WithNewAttribute)
			} else {
				assert.NotEqual(t, withoutSigNozAttrs, WithNewAttribute)
			}

		})
	}
}

// setupTestExporterWithConcurrency creates a new exporter with mock ClickHouse client and custom concurrency for testing
func setupTestExporterWithConcurrency(t *testing.T, mock driver.Conn, concurrency int) *clickhouseLogsExporter {
	opts := testOptions(t)
	id := uuid.New()
	opts = append(opts, WithClickHouseClient(mock), WithNewUsageCollector(id, mock), WithConcurrency(concurrency))

	cfg := &Config{
		DSN: "clickhouse://localhost:9000/test",
		AttributesLimits: AttributesLimits{
			FetchKeysInterval: 2 * time.Second,
			MaxDistinctValues: 25000,
		},
	}

	require.NoError(t, cfg.Validate())

	exporter, err := newExporter(
		exporter.Settings{},
		cfg,
		opts...,
	)

	if err != nil {
		t.Fatalf("failed to create exporter: %v", err)
	}

	return exporter
}

func TestConcurrencyCapacity(t *testing.T) {
	exporter := setupTestExporterWithConcurrency(t, nil, 7)
	assert.Equal(t, 7, cap(exporter.limiter))

	eventually(t, func() bool {
		return exporter.Shutdown(context.Background()) == nil
	})
}

func TestExporterConcurrency(t *testing.T) {
	tests := []struct {
		name        string
		logCount    int
		concurrency int
	}{
		{
			name:        "1_log",
			logCount:    1,
			concurrency: 3,
		},
		{
			name:        "7_logs",
			logCount:    7,
			concurrency: 3,
		},
		{
			name:        "10k_logs",
			logCount:    10000,
			concurrency: 3,
		},
		{
			name:        "2234_logs",
			logCount:    2234,
			concurrency: 3,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
			if err != nil {
				log.Fatalf("an error '%s' was not expected when opening a stub database connection", err)
			}

			// expect prepare batch for 5 tables
			tagStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_tag_attributes_v2")
			attributeKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_attribute_keys")
			resourceKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_resource_keys")
			logsStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2.*")
			logsResourceStatementV2 := mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2_resource.*")

			tagStatementV2.ExpectAppend()
			tagStatementV2.ExpectSend()
			attributeKeysStmt.ExpectAppend()
			attributeKeysStmt.ExpectSend()
			resourceKeysStmt.ExpectAppend()
			resourceKeysStmt.ExpectSend()
			// Expect appends for logs matching the log count
			for i := 0; i < tc.logCount; i++ {
				logsStatementV2.ExpectAppend()
			}
			logsStatementV2.ExpectSend()
			logsResourceStatementV2.ExpectAppend()
			logsResourceStatementV2.ExpectSend()

			mock.ExpectClose()

			exporter := setupTestExporterWithConcurrency(t, mock, tc.concurrency)
			logs := plogsgen.Generate(plogsgen.WithLogRecordCount(tc.logCount))

			err = exporter.pushLogsData(context.Background(), logs)
			require.NoError(t, err)

			err = exporter.Shutdown(context.Background())
			assert.Nil(t, err)

			eventually(t, func() bool {
				return mock.ExpectationsWereMet() == nil
			})
		})
	}
}

func TestProcessBody(t *testing.T) {
	testCases := []struct {
		name             string
		bodyJSONEnabled  bool
		promotedPaths    map[string]struct{}
		body             func() pcommon.Value
		originalBody     func() pcommon.Value
		expectedBody     string
		expectedBodyJSON string
		expectedPromoted string
	}{
		{
			name:            "BodyJSONDisabled_StringBody",
			bodyJSONEnabled: false,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				return pcommon.NewValueStr("test log message")
			},
			expectedBody:     "test log message",
			expectedBodyJSON: "{}",
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONDisabled_MapBody",
			bodyJSONEnabled: false,
			promotedPaths:   map[string]struct{}{"message": {}},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "structured")
				return v
			},
			expectedBody:     `{"message":"structured"}`,
			expectedBodyJSON: "{}",
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONEnabled_Stash_Ignored",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "raw text log")
				return v
			},
			originalBody: func() pcommon.Value {
				return pcommon.NewValueStr("spoofed original body")
			},
			expectedBody:     "",
			expectedBodyJSON: `{"message":"raw text log"}`,
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONEnabled_StringBody_NoStash_BodyEmpty",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{"message": {}},
			body: func() pcommon.Value {
				return pcommon.NewValueStr("plain line")
			},
			expectedBody:     "",
			expectedBodyJSON: `{"message":"plain line"}`,
			expectedPromoted: `{"message":"plain line"}`,
		},
		{
			name:            "BodyJSONEnabled_IntBody_Wrapped",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{"message": {}},
			body: func() pcommon.Value {
				return pcommon.NewValueInt(42)
			},
			expectedBody:     "",
			expectedBodyJSON: `{"message":"42"}`,
			expectedPromoted: `{"message":"42"}`,
		},
		{
			name:            "BodyJSONEnabled_SliceBody_Wrapped",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				v := pcommon.NewValueSlice()
				v.Slice().AppendEmpty().SetStr("a")
				v.Slice().AppendEmpty().SetInt(1)
				return v
			},
			expectedBody:     "",
			expectedBodyJSON: `{"message":"[\"a\",1]"}`,
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONEnabled_BytesBody_Wrapped",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				v := pcommon.NewValueBytes()
				v.Bytes().Append([]byte("raw bytes")...)
				return v
			},
			expectedBody:     "",
			expectedBodyJSON: `{"message":"raw bytes"}`,
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONEnabled_EmptyBody_Wrapped",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				return pcommon.NewValueEmpty()
			},
			expectedBody:     "",
			expectedBodyJSON: `{"message":""}`,
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONEnabled_MapBody_NoStash_BodyEmpty",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{"message": {}},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "test")
				return v
			},
			expectedBody:     "",
			expectedBodyJSON: `{"message":"test"}`,
			expectedPromoted: `{"message":"test"}`,
		},
		{
			name:            "BodyJSONEnabled_MapBody_NonFiniteAndOutOfInt64Doubles_Sanitized",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{"big": {}},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "m")
				v.Map().PutDouble("nan", math.NaN())
				v.Map().PutDouble("big", 18446744073709551615)
				v.Map().PutDouble("neg", -1e19)
				v.Map().PutDouble("ok", 1.5)
				s := v.Map().PutEmptySlice("arr")
				s.AppendEmpty().SetDouble(math.Inf(1))
				s.AppendEmpty().SetEmptyMap().PutDouble("h", 1e20)
				return v
			},
			expectedBody:     "",
			expectedBodyJSON: `{"arr":[null,{"h":1e+20}],"big":1.8446744073709552e+19,"message":"m","nan":null,"neg":-1e+19,"ok":1.5}`,
			expectedPromoted: `{"big":1.8446744073709552e+19}`,
		},
		{
			name:            "BodyJSONEnabled_MapBody_Int64RangeValues_Unchanged",
			bodyJSONEnabled: true,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutInt("max", math.MaxInt64)
				v.Map().PutInt("min", math.MinInt64)
				v.Map().PutDouble("whole", 200)
				v.Map().PutDouble("tiny", 1e-7)
				return v
			},
			expectedBody:     "",
			expectedBodyJSON: `{"max":9223372036854775807,"min":-9223372036854775808,"tiny":1e-07,"whole":200}`,
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONDisabled_MapBody_Stash_PromotedPaths",
			bodyJSONEnabled: false,
			promotedPaths:   map[string]struct{}{"message": {}},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "test")
				v.Map().PutInt("level", 1)
				return v
			},
			originalBody: func() pcommon.Value {
				return pcommon.NewValueStr(`{"level":1,"message":"test"}`)
			},
			expectedBody:     `{"level":1,"message":"test"}`,
			expectedBodyJSON: `{"level":1,"message":"test"}`,
			expectedPromoted: `{"message":"test"}`,
		},
		{
			name:            "BodyJSONDisabled_MapBody_Stash_NestedPromotedPaths",
			bodyJSONEnabled: false,
			promotedPaths: map[string]struct{}{
				"user.id": {},
				"message": {},
			},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "test")
				userMap := v.Map().PutEmptyMap("user")
				userMap.PutStr("id", "123")
				userMap.PutStr("name", "john")
				return v
			},
			originalBody: func() pcommon.Value {
				return pcommon.NewValueStr(`{"message":"test","user":{"id":"123","name":"john"}}`)
			},
			expectedBody:     `{"message":"test","user":{"id":"123","name":"john"}}`,
			expectedBodyJSON: `{"message":"test","user":{"id":"123","name":"john"}}`,
			expectedPromoted: `{"message":"test","user.id":"123"}`,
		},
		{
			name:            "BodyJSONDisabled_MapBody_Stash_MultiplePromotedPaths",
			bodyJSONEnabled: false,
			promotedPaths: map[string]struct{}{
				"level":      {},
				"user.id":    {},
				"user.name":  {},
				"user.roles": {},
				"message":    {},
			},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "test")
				v.Map().PutInt("level", 1)
				userMap := v.Map().PutEmptyMap("user")
				userMap.PutStr("id", "123")
				userMap.PutStr("name", "john")
				userMap.PutStr("email", "john@example.com")
				roles := userMap.PutEmptySlice("roles")
				roles.AppendEmpty().SetStr("admin")
				roles.AppendEmpty().SetStr("user")
				return v
			},
			originalBody: func() pcommon.Value {
				return pcommon.NewValueStr(`{"level":1,"message":"test","user":{"email":"john@example.com","id":"123","name":"john","roles":["admin","user"]}}`)
			},
			expectedBody:     `{"level":1,"message":"test","user":{"email":"john@example.com","id":"123","name":"john","roles":["admin","user"]}}`,
			expectedBodyJSON: `{"level":1,"message":"test","user":{"email":"john@example.com","id":"123","name":"john","roles":["admin","user"]}}`,
			expectedPromoted: `{"level":1,"message":"test","user.id":"123","user.name":"john","user.roles":["admin","user"]}`,
		},
		{
			name:            "BodyJSONDisabled_MapBody_Stash_RawTextRestored",
			bodyJSONEnabled: false,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "raw text log")
				return v
			},
			originalBody: func() pcommon.Value {
				return pcommon.NewValueStr("raw text log")
			},
			expectedBody:     "raw text log",
			expectedBodyJSON: `{"message":"raw text log"}`,
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONDisabled_MapBody_Stash_NormalizedJSONStringRestored",
			bodyJSONEnabled: false,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				v := pcommon.NewValueMap()
				v.Map().PutStr("message", "hi")
				v.Map().PutStr("level", "info")
				return v
			},
			originalBody: func() pcommon.Value {
				return pcommon.NewValueStr(`{"msg": "hi",   "level": "info"}`)
			},
			expectedBody:     `{"msg": "hi",   "level": "info"}`,
			expectedBodyJSON: `{"level":"info","message":"hi"}`,
			expectedPromoted: "{}",
		},
		{
			name:            "BodyJSONDisabled_StringBody_Stash_Restored",
			bodyJSONEnabled: false,
			promotedPaths:   map[string]struct{}{},
			body: func() pcommon.Value {
				return pcommon.NewValueStr("stringified by a pipeline")
			},
			originalBody: func() pcommon.Value {
				return pcommon.NewValueStr("original line")
			},
			expectedBody:     "original line",
			expectedBodyJSON: `{"message":"stringified by a pipeline"}`,
			expectedPromoted: "{}",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			// Create exporter with test configuration
			opts := testOptions(t)
			opts = append(opts, WithClickHouseClient(nil))
			id := uuid.New()
			opts = append(opts, WithNewUsageCollector(id, nil))

			exporter, err := newExporter(
				exporter.Settings{},
				&Config{
					DSN:                       "clickhouse://localhost:9000/test",
					BodyJSONEnabled:           testCase.bodyJSONEnabled,
					PromotedPathsSyncInterval: utils.ToPointer(5 * time.Minute),
					LogLevelConcurrency:       utils.ToPointer(1),
					AttributesLimits: AttributesLimits{
						FetchKeysInterval: 2 * time.Second,
						MaxDistinctValues: 25000,
					},
				},
				opts...,
			)
			require.NoError(t, err)

			// Set promoted paths
			if testCase.promotedPaths != nil {
				exporter.promotedPaths.Store(testCase.promotedPaths)
			} else {
				exporter.promotedPaths.Store(map[string]struct{}{})
			}

			// Create body value
			body := testCase.body()

			originalBody := pcommon.NewValueEmpty()
			hasOriginalBody := false
			if testCase.originalBody != nil {
				originalBody = testCase.originalBody()
				hasOriginalBody = true
			}

			// Process body
			bodyStr, bodyJSONStr, promotedStr := exporter.processBody(context.Background(), body, originalBody, hasOriginalBody)

			err = exporter.Shutdown(context.Background())
			require.NoError(t, err)

			// Verify results
			assert.Equal(t, testCase.expectedBody, bodyStr, "body string mismatch")
			assert.Equal(t, testCase.expectedBodyJSON, bodyJSONStr, "bodyJSON string mismatch")
			assert.Equal(t, testCase.expectedPromoted, promotedStr, "promoted string mismatch")
		})
	}
}

func TestProcessBodyNonMapCounter(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	opts := testOptions(t)
	opts = append(opts,
		WithClickHouseClient(nil),
		WithNewUsageCollector(uuid.New(), nil),
		WithMeter(provider.Meter(metadata.ScopeName)),
	)

	exp, err := newExporter(
		exporter.Settings{},
		&Config{
			DSN:                       "clickhouse://localhost:9000/test",
			BodyJSONEnabled:           true,
			PromotedPathsSyncInterval: utils.ToPointer(5 * time.Minute),
			LogLevelConcurrency:       utils.ToPointer(1),
			AttributesLimits: AttributesLimits{
				FetchKeysInterval: 2 * time.Second,
				MaxDistinctValues: 25000,
			},
		},
		opts...,
	)
	require.NoError(t, err)

	ctx := context.Background()
	mapBody := pcommon.NewValueMap()
	mapBody.Map().PutStr("message", "already a map")

	exp.processBody(ctx, pcommon.NewValueStr("first"), pcommon.NewValueEmpty(), false)
	exp.processBody(ctx, pcommon.NewValueStr("second"), pcommon.NewValueEmpty(), false)
	exp.processBody(ctx, pcommon.NewValueInt(42), pcommon.NewValueEmpty(), false)
	exp.processBody(ctx, mapBody, pcommon.NewValueEmpty(), false)

	require.NoError(t, exp.Shutdown(ctx))

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &rm))

	var recorded int64
	var found bool
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "exporter_non_map_body_records" {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			require.True(t, ok, "expected an int64 sum")
			require.Len(t, sum.DataPoints, 1)
			recorded = sum.DataPoints[0].Value
			found = true
		}
	}

	require.True(t, found, "counter was not recorded")
	assert.Equal(t, int64(3), recorded)
}

func TestGetJSONColumnBodyEmptyMap(t *testing.T) {
	body := pcommon.NewValueMap()
	b, err := json.Marshal(utils.SanitizeJSON(body.Map().AsRaw()))
	require.NoError(t, err)

	assert.Equal(t, string(b), getJSONColumnBody(body.Map().AsRaw()))
}

func TestExporterPushLogsDataChanges(t *testing.T) {
	type logRecord struct {
		id         string
		eventName  string
		age        time.Duration
		attributes map[string]string
	}

	type changesRow struct {
		source    string
		eventName string
		eventID   string
		age       time.Duration
		metadata  map[string]string
	}

	testCases := []struct {
		name               string
		changesDisabled    bool
		changesSendError   error
		resourceAttributes map[string]string
		records            []logRecord
		expectedRows       []changesRow
	}{
		{
			name:               "ResourceWithVersion_EarliestRecordDetected",
			resourceAttributes: map[string]string{"service.name": "checkout", "service.version": "1.4.2"},
			records: []logRecord{
				{id: "log-late", age: time.Minute},
				{id: "log-early", age: 3 * time.Minute},
				{id: "log-middle", age: 2 * time.Minute},
			},
			expectedRows: []changesRow{
				{source: changes.SourceDetected, age: 3 * time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "log_id": "log-early"}},
			},
		},
		{
			name:               "ResourceWithoutVersion_NoRow",
			resourceAttributes: map[string]string{"service.name": "cart"},
			records:            []logRecord{{id: "log-cart", age: time.Minute}},
		},
		{
			name:               "Disabled_ResourceWithVersion_NoRow",
			changesDisabled:    true,
			resourceAttributes: map[string]string{"service.name": "ledger", "service.version": "v7"},
			records:            []logRecord{{id: "log-ledger", age: time.Minute}},
		},
		{
			name:               "DeploymentEvent_PushedAndNotDetected",
			resourceAttributes: map[string]string{"service.name": "payments", "service.version": "2.0.0"},
			records: []logRecord{
				{id: "log-event", eventName: "signoz.deployment", age: 5 * time.Minute, attributes: map[string]string{"deployment.status": "succeeded", "vcs.ref.head.revision": "9f1c2ab", "http.method": "GET"}},
			},
			expectedRows: []changesRow{
				{source: changes.SourcePushed, eventName: "signoz.deployment", eventID: "log-event", age: 5 * time.Minute, metadata: map[string]string{"deployment.status": "succeeded", "vcs.ref.head.revision": "9f1c2ab", "log_id": "log-event"}},
			},
		},
		{
			name:               "DeploymentEventAndLog_PushedAndDetectedFromTheLog",
			resourceAttributes: map[string]string{"service.name": "search", "service.version": "3.1.0"},
			records: []logRecord{
				{id: "log-rollout", eventName: "signoz.deployment", age: 4 * time.Minute},
				{id: "log-first", age: time.Minute},
			},
			expectedRows: []changesRow{
				{source: changes.SourcePushed, eventName: "signoz.deployment", eventID: "log-rollout", age: 4 * time.Minute, metadata: map[string]string{"log_id": "log-rollout"}},
				{source: changes.SourceDetected, age: time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "log_id": "log-first"}},
			},
		},
		{
			name:               "DeploymentEventWithoutVersion_NoRow",
			resourceAttributes: map[string]string{"service.name": "inventory"},
			records:            []logRecord{{id: "log-unversioned", eventName: "signoz.deployment", age: time.Minute}},
		},
		{
			name:               "OtherEvent_Detected",
			resourceAttributes: map[string]string{"service.name": "billing", "service.version": "0.9.1"},
			records:            []logRecord{{id: "log-other", eventName: "device.app.lifecycle", age: 2 * time.Minute}},
			expectedRows: []changesRow{
				{source: changes.SourceDetected, age: 2 * time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "log_id": "log-other"}},
			},
		},
		{
			name:               "ChangesInsertFails_PushSucceeds",
			changesSendError:   errors.New("changes table is not reachable"),
			resourceAttributes: map[string]string{"service.name": "gateway", "service.version": "5.2.0"},
			records:            []logRecord{{id: "log-gateway", age: time.Minute}},
			expectedRows: []changesRow{
				{source: changes.SourceDetected, age: time.Minute, metadata: map[string]string{"service_attribute": "service.name", "version_attribute": "service.version", "log_id": "log-gateway"}},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
			require.NoError(t, err)
			mock.MatchExpectationsInOrder(false)

			statements := []*cmock.ExpectedPrepareBatch{
				mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_tag_attributes_v2"),
				mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_attribute_keys"),
				mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_resource_keys"),
				mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2.*"),
				mock.ExpectPrepareBatch("INSERT INTO signoz_logs.distributed_logs_v2_resource.*"),
			}
			for _, statement := range statements {
				statement.ExpectAppend()
				statement.ExpectSend()
			}

			if len(testCase.expectedRows) > 0 {
				changesStatement := mock.ExpectPrepareBatch("INSERT INTO signoz_metadata.distributed_changes")
				changesStatement.ExpectAppend()
				changesStatement.ExpectSend().WillReturnError(testCase.changesSendError)
			}

			mock.ExpectExec(".*insert into signoz_logs.distributed_usage.*").WithArgs()
			mock.ExpectClose()

			recorder := &logsRowRecorder{Conn: mock, query: "distributed_changes"}
			exporter := setupTestExporter(t, recorder)
			core, warnings := observer.New(zap.WarnLevel)
			if !testCase.changesDisabled {
				writer, err := changes.NewWriter(changes.DefaultConfig(), changes.Settings{
					Signal:     pipeline.SignalLogs,
					Conn:       recorder,
					Logger:     zap.New(core),
					Telemetry:  componenttest.NewNopTelemetrySettings(),
					ExporterID: "clickhouselogsexporter",
				})
				require.NoError(t, err)
				WithChangesWriter(writer)(exporter)
			}

			now := time.Now()
			logs := plogsgen.Generate(plogsgen.WithLogRecordCount(len(testCase.records)))
			for key, value := range testCase.resourceAttributes {
				logs.ResourceLogs().At(0).Resource().Attributes().PutStr(key, value)
			}

			for i, fixture := range testCase.records {
				record := logs.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(i)
				record.SetTimestamp(pcommon.NewTimestampFromTime(now.Add(-fixture.age)))
				record.SetEventName(fixture.eventName)
				record.Attributes().PutStr(constants.LogIDAttributeKey, fixture.id)
				for key, value := range fixture.attributes {
					record.Attributes().PutStr(key, value)
				}
			}

			require.NoError(t, exporter.pushLogsData(context.Background(), logs))

			// The usage of the push is recorded asynchronously, and is inserted on shutdown only when it is there.
			eventually(t, func() bool {
				usageRows, err := view.RetrieveData(SigNozLogsCount)
				if err != nil {
					return false
				}

				for _, usageRow := range usageRows {
					for _, usageTag := range usageRow.Tags {
						if usageTag.Key == usage.TagExporterIdKey && usageTag.Value == exporter.id.String() {
							return true
						}
					}
				}

				return false
			})
			require.NoError(t, exporter.Shutdown(context.Background()))

			rows := make([]changesRow, 0, len(recorder.rows))
			for _, row := range recorder.rows {
				require.Len(t, row, 9)
				metadata := row[8].([]any)
				require.Len(t, metadata, 2)
				assert.Equal(t, row[6], metadata[0])
				assert.Equal(t, row[6], row[7])
				assert.Equal(t, "logs", row[1])
				rows = append(rows, changesRow{
					source:    row[3].(string),
					eventName: row[4].(string),
					eventID:   row[5].(string),
					age:       now.Sub(time.UnixMilli(int64(row[6].(uint64)))).Truncate(time.Minute),
					metadata:  metadata[1].(map[string]string),
				})
			}

			assert.ElementsMatch(t, testCase.expectedRows, rows)
			assert.Equal(t, testCase.changesSendError != nil, len(warnings.FilterMessage("failed to insert changes").All()) == 1)
			eventually(t, func() bool {
				return mock.ExpectationsWereMet() == nil
			})
		})
	}
}
