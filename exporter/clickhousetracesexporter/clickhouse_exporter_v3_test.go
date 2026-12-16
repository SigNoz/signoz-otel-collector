package clickhousetracesexporter

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"reflect"
	"sort"
	"testing"
	"time"

	driver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/DATA-DOG/go-sqlmock"
	cmock "github.com/SigNoz/clickhouse-go-mock"
	"github.com/SigNoz/signoz-otel-collector/pkg/pdatagen/ptracesgen"
	"github.com/SigNoz/signoz-otel-collector/utils"
	goccyjson "github.com/goccy/go-json"
	"github.com/google/uuid"
	"github.com/jellydator/ttlcache/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opencensus.io/stats/view"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/zap"

	"github.com/SigNoz/signoz-otel-collector/exporter/clickhousetracesexporter/internal/metadata"
)

func Test_attributesData_add(t *testing.T) {

	type args struct {
		key   string
		value pcommon.Value
	}
	tests := []struct {
		name   string
		args   []args
		result attributesData
	}{
		{
			name: "test_string",
			args: []args{
				{
					key:   "test_key",
					value: pcommon.NewValueStr("test_string"),
				},
			},
			result: attributesData{
				StringMap: map[string]string{
					"test_key": "test_string",
				},
				NumberMap: map[string]float64{},
				BoolMap:   map[string]bool{},
				SpanAttributes: []SpanAttribute{
					{
						Key:         "test_key",
						TagType:     "tag",
						IsColumn:    false,
						StringValue: "test_string",
						DataType:    "string",
					},
				},
			},
		},
		{
			name: "test_all_type",
			args: []args{
				{
					key:   "double",
					value: pcommon.NewValueDouble(10.0),
				},
				{
					key:   "integer",
					value: pcommon.NewValueInt(10),
				},
				{
					key:   "bool",
					value: pcommon.NewValueBool(true),
				},
				{
					key: "map",
					value: func() pcommon.Value {
						v := pcommon.NewValueMap()
						m := v.Map()
						m.PutStr("nested_key", "nested_value")
						m.PutDouble("nested_double", 20.5)
						m.PutBool("nested_bool", false)
						return v
					}(),
				},
			},
			result: attributesData{
				StringMap: map[string]string{
					"map.nested_key": "nested_value",
				},
				NumberMap: map[string]float64{
					"double":            10.0,
					"integer":           10.0,
					"map.nested_double": 20.5,
				},
				BoolMap: map[string]bool{
					"bool":            true,
					"map.nested_bool": false,
				},
				SpanAttributes: []SpanAttribute{
					{
						Key:         "map.nested_key",
						TagType:     "tag",
						IsColumn:    false,
						StringValue: "nested_value",
						DataType:    "string",
					},
					{
						Key:         "double",
						TagType:     "tag",
						IsColumn:    false,
						NumberValue: 10.0,
						DataType:    "float64",
					},
					{
						Key:         "integer",
						TagType:     "tag",
						IsColumn:    false,
						NumberValue: 10.0,
						DataType:    "float64",
					},
					{
						Key:         "map.nested_double",
						TagType:     "tag",
						IsColumn:    false,
						NumberValue: 20.5,
						DataType:    "float64",
					},
					{
						Key:      "bool",
						TagType:  "tag",
						IsColumn: false,
						DataType: "bool",
					},
					{
						Key:      "map.nested_bool",
						TagType:  "tag",
						IsColumn: false,
						DataType: "bool",
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attrMap := attributesData{
				StringMap:      map[string]string{},
				NumberMap:      map[string]float64{},
				BoolMap:        map[string]bool{},
				SpanAttributes: []SpanAttribute{},
			}
			for _, arg := range tt.args {
				attrMap.add(arg.key, arg.value)
			}
			if !reflect.DeepEqual(tt.result.StringMap, attrMap.StringMap) {
				t.Errorf("StringMap mismatch: expected %v, got %v", tt.result.StringMap, attrMap.StringMap)
			}
			if !reflect.DeepEqual(tt.result.NumberMap, attrMap.NumberMap) {
				t.Errorf("NumberMap mismatch: expected %v, got %v", tt.result.NumberMap, attrMap.NumberMap)
			}
			if !reflect.DeepEqual(tt.result.BoolMap, attrMap.BoolMap) {
				t.Errorf("BoolMap mismatch: expected %v, got %v", tt.result.BoolMap, attrMap.BoolMap)
			}

			// For SpanAttributes, need to sort both slices first since order doesn't matter
			expectedAttrs := make([]SpanAttribute, len(tt.result.SpanAttributes))
			actualAttrs := make([]SpanAttribute, len(attrMap.SpanAttributes))
			copy(expectedAttrs, tt.result.SpanAttributes)
			copy(actualAttrs, attrMap.SpanAttributes)

			sort.Slice(expectedAttrs, func(i, j int) bool {
				return expectedAttrs[i].Key < expectedAttrs[j].Key
			})
			sort.Slice(actualAttrs, func(i, j int) bool {
				return actualAttrs[i].Key < actualAttrs[j].Key
			})

			if !reflect.DeepEqual(expectedAttrs, actualAttrs) {
				t.Errorf("SpanAttributes mismatch: expected %v, got %v", expectedAttrs, actualAttrs)
			}
		})
	}
}

func Test_populateEventsV3(t *testing.T) {
	type args struct {
		events                       ptrace.SpanEventSlice
		span                         *SpanV3
		lowCardinalExceptionGrouping bool
	}
	tests := []struct {
		name   string
		args   args
		result SpanV3
	}{
		{
			name: "test_exception",
			args: args{
				events: func() ptrace.SpanEventSlice {
					events := ptrace.NewSpanEventSlice()
					event := events.AppendEmpty()
					event.SetName("exception")
					event.SetTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					attrs := event.Attributes()
					attrs.PutStr("exception.type", "RuntimeError")
					attrs.PutStr("exception.message", "Something went wrong")
					attrs.PutStr("exception.stacktrace", "at line 42\nat line 43")
					return events
				}(),
				span:                         &SpanV3{},
				lowCardinalExceptionGrouping: false,
			},
			result: SpanV3{
				ErrorEvents: []ErrorEvent{
					{
						Event: Event{
							Name:         "exception",
							TimeUnixNano: uint64(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)).AsTime().UnixNano()),
							AttributeMap: map[string]string{
								"exception.type":       "RuntimeError",
								"exception.message":    "Something went wrong",
								"exception.stacktrace": "at line 42\nat line 43",
							},
							IsError: true,
						},
						ErrorGroupID: "092cbbd898be10d4d3d1843203b177cb",
					},
				},
			},
		},
		{
			name: "test_multiple_exception",
			args: args{
				events: func() ptrace.SpanEventSlice {
					events := ptrace.NewSpanEventSlice()
					event := events.AppendEmpty()
					event.SetName("exception")
					event.SetTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					attrs := event.Attributes()
					attrs.PutStr("exception.type", "RuntimeError")

					event1 := events.AppendEmpty()
					event1.SetName("exception")
					event1.SetTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					attrs1 := event1.Attributes()
					attrs1.PutStr("exception.type", "DBError")
					return events
				}(),
				span:                         &SpanV3{},
				lowCardinalExceptionGrouping: false,
			},
			result: SpanV3{
				ErrorEvents: []ErrorEvent{
					{
						Event: Event{
							Name:         "exception",
							TimeUnixNano: uint64(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)).AsTime().UnixNano()),
							AttributeMap: map[string]string{
								"exception.type": "RuntimeError",
							},
							IsError: true,
						},
						ErrorGroupID: "a334b8fdd25f8fb3e632228494604ee1",
					},
					{
						Event: Event{
							Name:         "exception",
							TimeUnixNano: uint64(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)).AsTime().UnixNano()),
							AttributeMap: map[string]string{
								"exception.type": "DBError",
							},
							IsError: true,
						},
						ErrorGroupID: "53a46afc505d4ced5e483a9748486656",
					},
				},
			},
		},
		// OTel semconv domain-specific exception event names should also be
		// recognized. See: https://opentelemetry.io/docs/specs/semconv/http/http-exceptions/
		{
			name: "test_http_client_request_exception",
			args: args{
				events: func() ptrace.SpanEventSlice {
					events := ptrace.NewSpanEventSlice()
					event := events.AppendEmpty()
					event.SetName("http.client.request.exception")
					event.SetTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					attrs := event.Attributes()
					attrs.PutStr("exception.type", "TimeoutError")
					attrs.PutStr("exception.message", "request timed out")
					return events
				}(),
				span:                         &SpanV3{},
				lowCardinalExceptionGrouping: false,
			},
			result: SpanV3{
				ErrorEvents: []ErrorEvent{
					{
						Event: Event{
							Name:         "http.client.request.exception",
							TimeUnixNano: uint64(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)).AsTime().UnixNano()),
							AttributeMap: map[string]string{
								"exception.type":    "TimeoutError",
								"exception.message": "request timed out",
							},
							IsError: true,
						},
						ErrorGroupID: "62de452df58795e9c308a703ccad5a3d",
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			populateEventsV3(tt.args.events, tt.args.span, tt.args.lowCardinalExceptionGrouping)
			// Compare everything except ErrorID which is randomly generated
			for i := range tt.result.ErrorEvents {
				expected := tt.result.ErrorEvents[i]
				actual := tt.args.span.ErrorEvents[i]

				// Clear ErrorIDs before comparison
				expected.ErrorID = ""
				actual.ErrorID = ""

				if !reflect.DeepEqual(expected, actual) {
					t.Errorf("ErrorEvent[%d] mismatch:\nexpected: %+v\ngot: %+v", i, expected, actual)
				}
			}
		})
	}
}

func Test_newStructuredSpanV3(t *testing.T) {
	type args struct {
		bucketStart uint64
		fingerprint string
		otelSpan    ptrace.Span
		ServiceName string
		resource    pcommon.Resource
		scope       pcommon.InstrumentationScope
		config      storageConfig
	}
	tests := []struct {
		name    string
		args    args
		want    *SpanV3
		wantErr bool
	}{
		{
			name: "test_structured_span",
			args: args{
				bucketStart: 0,
				fingerprint: "test_fingerprint",
				otelSpan: func() ptrace.Span {
					span := ptrace.NewSpan()
					span.SetName("test_span")
					attrs := span.Attributes()
					attrs.PutStr("test_key", "test_value")
					attrs.PutStr("http.url", "http://test.com")
					attrs.PutStr("http.method", "GET")
					attrs.PutStr("http.host", "test.com")
					attrs.PutStr("db.name", "test_db")
					attrs.PutStr("db.operation", "test_operation")
					attrs.PutStr("http.status_code", "200")
					span.SetStartTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					span.SetEndTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					span.SetKind(ptrace.SpanKindServer)
					span.SetTraceID(pcommon.NewTraceIDEmpty())
					span.SetSpanID(pcommon.NewSpanIDEmpty())
					return span
				}(),
				ServiceName: "test_service",
				resource: func() pcommon.Resource {
					resource := pcommon.NewResource()
					resource.Attributes().PutStr("service.name", "test_service")
					resource.Attributes().PutInt("num", 10)
					v := resource.Attributes().PutEmptyMap("mymap")
					v.PutStr("map_key", "map_val")
					v.PutDouble("map_double", 20.5)
					return resource
				}(),
				scope:  ptrace.NewScopeSpans().Scope(),
				config: storageConfig{},
			},
			want: &SpanV3{
				TsBucketStart:     0,
				FingerPrint:       "test_fingerprint",
				StartTimeUnixNano: uint64(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)).AsTime().UnixNano()),
				DurationNano:      0,
				Name:              "test_span",
				Kind:              2,
				SpanKind:          "Server",
				StatusCodeString:  "Unset",
				AttributeString: map[string]string{
					"db.name":          "test_db",
					"db.operation":     "test_operation",
					"http.host":        "test.com",
					"http.method":      "GET",
					"http.status_code": "200",
					"http.url":         "http://test.com",
					"test_key":         "test_value",
				},
				AttributesNumber:         map[string]float64{},
				BillableAttributesNumber: map[string]float64{},
				AttributesBool:           map[string]bool{},
				ResourcesString: map[string]string{
					"mymap.map_double": "20.5",
					"mymap.map_key":    "map_val",
					"service.name":     "test_service",
					"num":              "10",
				},
				BillableResourcesString: map[string]string{
					"mymap.map_double": "20.5",
					"mymap.map_key":    "map_val",
					"service.name":     "test_service",
					"num":              "10",
				},

				HttpUrl:            "http://test.com",
				HttpMethod:         "GET",
				HttpHost:           "test.com",
				DBName:             "test_db",
				DBOperation:        "test_operation",
				ResponseStatusCode: "200",

				IsRemote:    "unknown",
				HasError:    false,
				References:  `[{"refType":"CHILD_OF"}]`,
				ServiceName: "test_service",
				Scope:       NewInstrumentationScope(ptrace.NewScopeSpans().Scope()),
			},
			wantErr: false,
		},
		{
			name: "test_structured_span_with_scope",
			args: args{
				bucketStart: 0,
				fingerprint: "test_fingerprint",
				otelSpan: func() ptrace.Span {
					span := ptrace.NewSpan()
					span.SetName("test_span")
					span.SetStartTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					span.SetEndTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					span.SetKind(ptrace.SpanKindServer)
					span.SetTraceID(pcommon.NewTraceIDEmpty())
					span.SetSpanID(pcommon.NewSpanIDEmpty())
					return span
				}(),
				ServiceName: "test_service",
				resource: func() pcommon.Resource {
					resource := pcommon.NewResource()
					resource.Attributes().PutStr("service.name", "test_service")
					return resource
				}(),
				scope: func() pcommon.InstrumentationScope {
					ss := ptrace.NewScopeSpans()
					ss.Scope().SetName("io.opentelemetry.contrib.mongodb")
					ss.Scope().SetVersion("1.2.3")
					ss.Scope().Attributes().PutStr("custom.key", "custom.value")
					ss.Scope().Attributes().PutStr("another.key", "another.value")
					return ss.Scope()
				}(),
				config: storageConfig{},
			},
			want: &SpanV3{
				TsBucketStart:            0,
				FingerPrint:              "test_fingerprint",
				StartTimeUnixNano:        uint64(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)).AsTime().UnixNano()),
				DurationNano:             0,
				Name:                     "test_span",
				Kind:                     2,
				SpanKind:                 "Server",
				StatusCodeString:         "Unset",
				AttributeString:          map[string]string{},
				AttributesNumber:         map[string]float64{},
				BillableAttributesNumber: map[string]float64{},
				AttributesBool:           map[string]bool{},
				ResourcesString: map[string]string{
					"service.name": "test_service",
				},
				BillableResourcesString: map[string]string{
					"service.name": "test_service",
				},
				Scope: NewInstrumentationScope(func() pcommon.InstrumentationScope {
					ss := ptrace.NewScopeSpans()
					ss.Scope().SetName("io.opentelemetry.contrib.mongodb")
					ss.Scope().SetVersion("1.2.3")
					ss.Scope().Attributes().PutStr("custom.key", "custom.value")
					ss.Scope().Attributes().PutStr("another.key", "another.value")
					return ss.Scope()
				}()),
				IsRemote:    "unknown",
				HasError:    false,
				References:  `[{"refType":"CHILD_OF"}]`,
				ServiceName: "test_service",
			},
			wantErr: false,
		},
		{
			name: "test_structured_span_with_signoz_resources",
			args: args{
				bucketStart: 0,
				fingerprint: "test_fingerprint",
				otelSpan: func() ptrace.Span {
					span := ptrace.NewSpan()
					span.SetName("test_span")
					attrs := span.Attributes()
					attrs.PutStr("test_key", "test_value")
					attrs.PutStr("http.url", "http://test.com")
					attrs.PutStr("http.method", "GET")
					attrs.PutStr("http.host", "test.com")
					attrs.PutStr("db.name", "test_db")
					attrs.PutStr("db.operation", "test_operation")
					attrs.PutStr("http.status_code", "200")
					span.SetStartTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					span.SetEndTimestamp(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)))
					span.SetKind(ptrace.SpanKindServer)
					span.SetTraceID(pcommon.NewTraceIDEmpty())
					span.SetSpanID(pcommon.NewSpanIDEmpty())
					return span
				}(),
				ServiceName: "test_service",
				resource: func() pcommon.Resource {
					resource := pcommon.NewResource()
					resource.Attributes().PutStr("service.name", "test_service")
					// this resource shouldn't show up in the final generated span
					resource.Attributes().PutStr("signoz.workspace.internal.test", "test_internal")
					resource.Attributes().PutInt("num", 10)
					v := resource.Attributes().PutEmptyMap("mymap")
					v.PutStr("map_key", "map_val")
					v.PutDouble("map_double", 20.5)
					return resource
				}(),
				scope:  ptrace.NewScopeSpans().Scope(),
				config: storageConfig{},
			},
			want: &SpanV3{
				TsBucketStart:     0,
				FingerPrint:       "test_fingerprint",
				StartTimeUnixNano: uint64(pcommon.NewTimestampFromTime(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)).AsTime().UnixNano()),
				DurationNano:      0,
				Name:              "test_span",
				Kind:              2,
				SpanKind:          "Server",
				StatusCodeString:  "Unset",
				AttributeString: map[string]string{
					"db.name":          "test_db",
					"db.operation":     "test_operation",
					"http.host":        "test.com",
					"http.method":      "GET",
					"http.status_code": "200",
					"http.url":         "http://test.com",
					"test_key":         "test_value",
				},
				AttributesNumber:         map[string]float64{},
				BillableAttributesNumber: map[string]float64{},
				AttributesBool:           map[string]bool{},
				ResourcesString: map[string]string{
					"mymap.map_double":               "20.5",
					"mymap.map_key":                  "map_val",
					"service.name":                   "test_service",
					"num":                            "10",
					"signoz.workspace.internal.test": "test_internal",
				},
				BillableResourcesString: map[string]string{
					"mymap.map_double": "20.5",
					"mymap.map_key":    "map_val",
					"service.name":     "test_service",
					"num":              "10",
				},

				HttpUrl:            "http://test.com",
				HttpMethod:         "GET",
				HttpHost:           "test.com",
				DBName:             "test_db",
				DBOperation:        "test_operation",
				ResponseStatusCode: "200",

				IsRemote:    "unknown",
				HasError:    false,
				References:  `[{"refType":"CHILD_OF"}]`,
				ServiceName: "test_service",
				Scope:       NewInstrumentationScope(ptrace.NewScopeSpans().Scope()),
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newStructuredSpanV3(tt.args.bucketStart, tt.args.fingerprint, tt.args.otelSpan, tt.args.ServiceName, tt.args.resource, tt.args.scope, tt.args.config, nil)
			if (err != nil) != tt.wantErr {
				t.Errorf("newStructuredSpanV3() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			got.Tenant = nil
			if got.TsBucketStart != tt.want.TsBucketStart ||
				got.FingerPrint != tt.want.FingerPrint ||
				got.StartTimeUnixNano != tt.want.StartTimeUnixNano ||
				got.Name != tt.want.Name ||
				got.Kind != tt.want.Kind ||
				got.SpanKind != tt.want.SpanKind ||
				!reflect.DeepEqual(got.AttributeString, tt.want.AttributeString) ||
				!reflect.DeepEqual(got.AttributesNumber, tt.want.AttributesNumber) ||
				!reflect.DeepEqual(got.BillableAttributesNumber, tt.want.BillableAttributesNumber) ||
				!reflect.DeepEqual(got.AttributesBool, tt.want.AttributesBool) ||
				!reflect.DeepEqual(got.ResourcesString, tt.want.ResourcesString) ||
				!reflect.DeepEqual(got.BillableResourcesString, tt.want.BillableResourcesString) ||
				got.ServiceName != tt.want.ServiceName ||
				got.HttpUrl != tt.want.HttpUrl ||
				got.HttpMethod != tt.want.HttpMethod ||
				got.HttpHost != tt.want.HttpHost ||
				got.DBName != tt.want.DBName ||
				got.DBOperation != tt.want.DBOperation ||
				got.ResponseStatusCode != tt.want.ResponseStatusCode ||
				got.IsRemote != tt.want.IsRemote ||
				got.HasError != tt.want.HasError ||
				got.References != tt.want.References ||
				got.Scope.Name != tt.want.Scope.Name ||
				got.Scope.Version != tt.want.Scope.Version ||
				!reflect.DeepEqual(got.Scope.Attributes, tt.want.Scope.Attributes) {
				t.Errorf("newStructuredSpanV3() mismatch:\ngot = %+v\nwant = %+v", got, tt.want)
			}

			// Verify scope attributes are registered in SpanAttributes with tag_type="scope"
			gotScopeAttrs := make(map[string]string)
			for _, sa := range got.SpanAttributes {
				if sa.TagType == "scope" {
					gotScopeAttrs[sa.Key] = sa.StringValue
				}
			}
			wantScopeAttrs := make(map[string]string)
			if tt.want.Scope.Name != "" {
				wantScopeAttrs["scope.name"] = tt.want.Scope.Name
			}
			if tt.want.Scope.Version != "" {
				wantScopeAttrs["scope.version"] = tt.want.Scope.Version
			}
			for k, v := range tt.want.Scope.Attributes {
				wantScopeAttrs[k] = v
			}
			if !reflect.DeepEqual(gotScopeAttrs, wantScopeAttrs) {
				t.Errorf("scope SpanAttributes mismatch:\ngot = %+v\nwant = %+v", gotScopeAttrs, wantScopeAttrs)
			}
		})
	}
}

func eventually(t *testing.T, f func() bool) {
	assert.Eventually(t, f, 10*time.Second, 100*time.Millisecond)
}

func testWriterOptions() []WriterOption {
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
		ttlcache.WithTTL[string, struct{}](distributedTracesResourceV2Seconds*time.Second),
		ttlcache.WithDisableTouchOnHit[string, struct{}](),
		ttlcache.WithCapacity[string, struct{}](100000),
	)
	go rfCache.Start()

	meter := noop.NewMeterProvider().Meter(metadata.ScopeName)

	attrsLimits := AttributesLimits{
		FetchKeysInterval: 10 * time.Minute,
		MaxDistinctValues: 25000,
	}

	return []WriterOption{
		WithLogger(zap.NewNop()),
		WithMeter(meter),
		WithKeysCache(keysCache),
		WithRFCache(rfCache),
		WithAttributesLimits(attrsLimits),
	}
}

// setupTestExporter creates a new exporter with mock ClickHouse client for testing
func setupTestExporter(t *testing.T, mock driver.Conn) *clickhouseTracesExporter {
	writerOpts := testWriterOptions()
	writerOpts = append(writerOpts, WithClickHouseClient(mock))
	id := uuid.New()
	exporterOpts := []TraceExporterOption{
		WithNewUsageCollector(id, mock, zap.NewNop()),
	}
	writerOpts = append(writerOpts, WithExporterID(id))

	exporter, err := newExporter(&Config{}, exporter.Settings{TelemetrySettings: component.TelemetrySettings{Logger: zap.NewNop()}}, writerOpts, exporterOpts)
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

	exporter := setupTestExporter(t, mock)

	err = exporter.Shutdown(context.Background())
	assert.Nil(t, err)

	eventually(t, func() bool {
		return mock.ExpectationsWereMet() == nil
	})
}

func TestExporterPushTracesData(t *testing.T) {
	mock, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
	if err != nil {
		log.Fatalf("an error '%s' was not expected when opening a stub database connection", err)
	}
	mock.MatchExpectationsInOrder(false)

	// expect prepare batch for 5 tables
	indexV3Statement := mock.ExpectPrepareBatch("INSERT INTO signoz_traces.distributed_signoz_index_v3")
	errorIndexV2Statement := mock.ExpectPrepareBatch("INSERT INTO signoz_traces.distributed_signoz_error_index_v2")
	attributeKeysStmt := mock.ExpectPrepareBatch("INSERT INTO signoz_traces.distributed_span_attributes_keys")
	tagAttributesV2Statement := mock.ExpectPrepareBatch("INSERT INTO signoz_traces.distributed_tag_attributes_v2")
	resourceStatement := mock.ExpectPrepareBatch("INSERT INTO signoz_traces.distributed_traces_v3_resource")

	indexV3Statement.ExpectAppend()
	indexV3Statement.ExpectSend()
	errorIndexV2Statement.ExpectAppend()
	errorIndexV2Statement.ExpectSend()
	attributeKeysStmt.ExpectAppend()
	attributeKeysStmt.ExpectSend()
	tagAttributesV2Statement.ExpectAppend()
	tagAttributesV2Statement.ExpectSend()
	resourceStatement.ExpectAppend()
	resourceStatement.ExpectSend()

	// make sure usage is inserted on shutdown
	mock.ExpectExec(".*insert into signoz_traces.distributed_usage.*").WithArgs()

	exporter := setupTestExporter(t, mock)

	traces := ptracesgen.Generate()

	err = exporter.pushTraceDataV3(context.Background(), traces)
	if err != nil {
		t.Fatalf("failed to push traces data: %v", err)
	}

	eventually(t, func() bool {
		rows, err := view.RetrieveData(SigNozSpansCount)
		return err == nil && len(rows) > 0
	})

	err = exporter.Shutdown(context.Background())
	assert.Nil(t, err)

	eventually(t, func() bool {
		t.Log("ExpectationsWereMet", mock.ExpectationsWereMet())
		return mock.ExpectationsWereMet() == nil
	})
}

func TestPopulateCustomAttrsAndAttrs(t *testing.T) {
	tests := []struct {
		name             string
		spanKind         int8
		attrs            map[string]string
		expectedHTTPHost string
		expectedHTTPURL  string
	}{
		{
			name:             "http.host sets HttpHost",
			spanKind:         3,
			attrs:            map[string]string{"http.host": "api.example.com"},
			expectedHTTPHost: "api.example.com",
		},
		{
			name:             "net.peer.name sets HttpHost",
			spanKind:         3,
			attrs:            map[string]string{"net.peer.name": "peer.example.com"},
			expectedHTTPHost: "peer.example.com",
		},
		{
			name:             "url.full sets HttpHost fallback for external span",
			spanKind:         3,
			attrs:            map[string]string{"url.full": "https://api.example.com:8080/path"},
			expectedHTTPHost: "api.example.com",
			expectedHTTPURL:  "https://api.example.com:8080/path",
		},
		{
			name:             "url.full does not set HttpHost for non-external span",
			spanKind:         2, // SERVER
			attrs:            map[string]string{"url.full": "https://api.example.com/path"},
			expectedHTTPHost: "",
			expectedHTTPURL:  "https://api.example.com/path",
		},
		{
			name:     "explicit host takes precedence over URL fallback",
			spanKind: 3,
			attrs: map[string]string{
				"url.full":  "https://url-host.com/path",
				"http.host": "explicit-host.com",
			},
			expectedHTTPHost: "explicit-host.com",
			expectedHTTPURL:  "https://url-host.com/path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			span := &SpanV3{Kind: tt.spanKind}
			attrs := pcommon.NewMap()
			for k, v := range tt.attrs {
				attrs.PutStr(k, v)
			}

			populateCustomAttrsAndAttrs(attrs, span)

			assert.Equal(t, tt.expectedHTTPHost, span.HttpHost)
			assert.Equal(t, tt.expectedHTTPURL, span.HttpUrl)
		})
	}
}

func makeMap(fn func(m pcommon.Map)) pcommon.Map {
	m := pcommon.NewMap()
	fn(m)
	return m
}

func Test_getAttributesJSON(t *testing.T) {
	tests := []struct {
		name  string
		attrs pcommon.Map
		// want is compared against the round-tripped (json.Unmarshal) result, not the raw
		// string, since map key ordering in the marshaled JSON is not guaranteed. Numbers
		// decode back as float64 since that's how encoding/json unmarshals into any.
		want map[string]any
	}{
		{
			name:  "no attributes",
			attrs: pcommon.NewMap(),
			want:  map[string]any{},
		},
		{
			name: "scalars",
			attrs: makeMap(func(m pcommon.Map) {
				m.PutStr("s", "hello")
				m.PutInt("i", 42)
				m.PutDouble("d", 3.14)
				m.PutBool("b", true)
			}),
			want: map[string]any{
				"s": "hello",
				"i": float64(42),
				"d": 3.14,
				"b": true,
			},
		},
		{
			// Homogeneous slices of each primitive element type in one case.
			name: "primitive slices of each type",
			attrs: makeMap(func(m pcommon.Map) {
				strs := m.PutEmptySlice("tags")
				strs.AppendEmpty().SetStr("stop")
				strs.AppendEmpty().SetStr("length")
				ints := m.PutEmptySlice("counts")
				ints.AppendEmpty().SetInt(1)
				ints.AppendEmpty().SetInt(2)
				dbls := m.PutEmptySlice("scores")
				dbls.AppendEmpty().SetDouble(0.1)
				dbls.AppendEmpty().SetDouble(0.9)
				bools := m.PutEmptySlice("flags")
				bools.AppendEmpty().SetBool(true)
				bools.AppendEmpty().SetBool(false)
			}),
			want: map[string]any{
				"tags":   []any{"stop", "length"},
				"counts": []any{float64(1), float64(2)},
				"scores": []any{0.1, 0.9},
				"flags":  []any{true, false},
			},
		},
		{
			name: "empty slice, empty map, and null",
			attrs: makeMap(func(m pcommon.Map) {
				m.PutEmptySlice("empty_slice")
				m.PutEmptyMap("empty_map")
				m.PutEmpty("nothing")
			}),
			want: map[string]any{
				"empty_slice": []any{},
				"empty_map":   map[string]any{},
				"nothing":     nil,
			},
		},
		{
			name: "nested map is recursed into",
			attrs: makeMap(func(m pcommon.Map) {
				nested := m.PutEmptyMap("meta")
				nested.PutStr("env", "prod")
				inner := nested.PutEmptySlice("codes")
				inner.AppendEmpty().SetInt(200)
				inner.AppendEmpty().SetInt(404)
			}),
			want: map[string]any{
				"meta": map[string]any{
					"env":   "prod",
					"codes": []any{float64(200), float64(404)},
				},
			},
		},
		{
			// A map's sibling keys can be of any type — unlike arrays.
			name: "scalar key alongside nested map key at the same level",
			attrs: makeMap(func(m pcommon.Map) {
				m.PutStr("a", "value")
				nested := m.PutEmptyMap("b")
				nested.PutStr("b1", "value-b1")
			}),
			want: map[string]any{
				"a": "value",
				"b": map[string]any{"b1": "value-b1"},
			},
		},
		{
			// AsRaw() base64-encodes Bytes values, and json.Marshal of []byte does the same.
			name: "bytes attribute becomes base64 string",
			attrs: makeMap(func(m pcommon.Map) {
				m.PutEmptyBytes("raw").FromRaw([]byte{0xde, 0xad, 0xbe, 0xef})
			}),
			want: map[string]any{"raw": "3q2+7w=="},
		},
		{
			// Heterogeneous arrays (invalid per the OTel spec but not prevented by the SDK types) are preserved as-is.
			name: "mixed-type slice: every value preserved with its own type",
			attrs: makeMap(func(m pcommon.Map) {
				s := m.PutEmptySlice("mixed")
				s.AppendEmpty().SetStr("ok")
				s.AppendEmpty().SetInt(42)
			}),
			want: map[string]any{"mixed": []any{"ok", float64(42)}},
		},
		{
			name: "slice of slices",
			attrs: makeMap(func(m pcommon.Map) {
				outer := m.PutEmptySlice("nested_slices")
				inner := outer.AppendEmpty().SetEmptySlice()
				inner.AppendEmpty().SetStr("a")
				inner.AppendEmpty().SetStr("b")
			}),
			want: map[string]any{"nested_slices": []any{[]any{"a", "b"}}},
		},
		{
			name: "slice of maps",
			attrs: makeMap(func(m pcommon.Map) {
				s := m.PutEmptySlice("map_slice")
				inner := s.AppendEmpty().SetEmptyMap()
				inner.PutStr("k", "v")
			}),
			want: map[string]any{"map_slice": []any{map[string]any{"k": "v"}}},
		},
		{
			name: "mixed map/scalar slice preserved losslessly",
			attrs: makeMap(func(m pcommon.Map) {
				s := m.PutEmptySlice("mixed_map")
				inner := s.AppendEmpty().SetEmptyMap()
				inner.PutStr("k", "v")
				s.AppendEmpty().SetStr("oops")
			}),
			want: map[string]any{"mixed_map": []any{map[string]any{"k": "v"}, "oops"}},
		},
		{
			// Regression guard: same panic risk for Value.Slice() on a mismatched element.
			name: "mixed slice/scalar slice preserved losslessly",
			attrs: makeMap(func(m pcommon.Map) {
				s := m.PutEmptySlice("mixed_slice")
				inner := s.AppendEmpty().SetEmptySlice()
				inner.AppendEmpty().SetStr("a")
				s.AppendEmpty().SetStr("oops")
			}),
			want: map[string]any{"mixed_slice": []any{[]any{"a"}, "oops"}},
		},
		{
			// The exhaustive NaN/Inf/nesting matrix lives in utils.TestSanitizeJSON.
			name: "NaN double is sanitized to null, siblings preserved",
			attrs: makeMap(func(m pcommon.Map) {
				m.PutDouble("nan", math.NaN())
				m.PutStr("ok", "fine")
			}),
			want: map[string]any{"nan": nil, "ok": "fine"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attrs := tt.attrs.AsRaw()
			utils.SanitizeJSON(attrs)
			gotJSON := getAttributesJSON(attrs, pcommon.TraceID{}, pcommon.SpanID{})

			var got map[string]any
			require.NoError(t, json.Unmarshal([]byte(gotJSON), &got))
			assert.Equal(t, tt.want, got)
		})
	}
}

// Test_goccyErrorsOnNonFiniteFloats pins the assumption (goccy/go-json) returns
// an error, rather than silently emitting invalid `NaN`/`Inf` tokens.
func Test_goccyErrorsOnNonFiniteFloats(t *testing.T) {
	for _, f := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, err := goccyjson.Marshal(map[string]any{"x": f})
		require.Error(t, err, "goccy must error on non-finite float %v", f)
	}
}

func Test_billableNumberAttributes(t *testing.T) {
	testCases := []struct {
		name  string
		attrs map[string]float64
		want  map[string]float64
	}{
		{
			name:  "NoPricingAttrs_ReturnedUnchanged",
			attrs: map[string]float64{"http.status_code": 200, "gen_ai.usage.input_tokens": 1200},
			want:  map[string]float64{"http.status_code": 200, "gen_ai.usage.input_tokens": 1200},
		},
		{
			name: "PricingAttrs_Dropped",
			attrs: map[string]float64{
				"gen_ai.usage.output_tokens":                        340,
				"signoz.gen_ai.usage.input_tokens.cost":             0.006,
				"signoz.gen_ai.usage.output_tokens.cost":            0.0051,
				"signoz.gen_ai.usage.cache_read.input_tokens.cost":  0,
				"signoz.gen_ai.usage.cache_write.input_tokens.cost": 0,
				"signoz.gen_ai.usage.tokens.cost":                   0.0111,
			},
			want: map[string]float64{"gen_ai.usage.output_tokens": 340},
		},
		{
			name:  "OnlyPricingAttrs_Empty",
			attrs: map[string]float64{"signoz.gen_ai.usage.tokens.cost": 0.25},
			want:  map[string]float64{},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, billableNumberAttributes(testCase.attrs))
		})
	}
}

func TestPopulateCustomAttrsAndAttrsPrefersCurrentSemconvNames(t *testing.T) {
	span := &SpanV3{Kind: 3}
	attrs := pcommon.NewMap()
	attrs.PutStr("http.status_code", "400")
	attrs.PutStr("http.response.status_code", "201")
	attrs.PutStr("http.url", "https://legacy.example/path")
	attrs.PutStr("url.full", "https://current.example/path")
	attrs.PutStr("http.method", "POST")
	attrs.PutStr("http.request.method", "GET")
	attrs.PutStr("db.name", "legacy")
	attrs.PutStr("db.namespace", "current")
	attrs.PutStr("db.operation", "legacy-operation")
	attrs.PutStr("db.operation.name", "current-operation")
	attrs.PutStr("net.peer.name", "legacy-peer")
	attrs.PutStr("server.address", "current-peer")

	populateCustomAttrsAndAttrs(attrs, span)

	assert.Equal(t, "201", span.ResponseStatusCode)
	assert.Equal(t, "https://current.example/path", span.HttpUrl)
	assert.Equal(t, "current.example", span.ExternalHttpUrl)
	assert.Equal(t, "GET", span.HttpMethod)
	assert.Equal(t, "GET", span.ExternalHttpMethod)
	assert.Equal(t, "current", span.DBName)
	assert.Equal(t, "current-operation", span.DBOperation)
	assert.Equal(t, "current-peer", span.HttpHost)
}

func TestPopulateCustomAttrsAndAttrsResolvesFamiliesLikeTheProcessor(t *testing.T) {
	testCases := []struct {
		name       string
		attrs      map[string]any
		wantDBName string
		wantMethod string
	}{
		{
			name:       "CassandraKeyspaceOnly",
			attrs:      map[string]any{"db.cassandra.keyspace": "orders"},
			wantDBName: "orders",
		},
		{
			name:       "ElasticsearchClusterAndDBName_ClusterWins",
			attrs:      map[string]any{"db.name": "logs-index", "db.elasticsearch.cluster.name": "search-eu"},
			wantDBName: "search-eu",
		},
		{
			name:       "EmptyNamespace_DBName",
			attrs:      map[string]any{"db.namespace": "", "db.name": "inventory"},
			wantDBName: "inventory",
		},
		{
			name:       "EmptyCurrentMethod_OldMethod",
			attrs:      map[string]any{"http.request.method": "", "http.method": "DELETE"},
			wantMethod: "DELETE",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			span := &SpanV3{Kind: 2}
			attrs := pcommon.NewMap()
			require.NoError(t, attrs.FromRaw(testCase.attrs))

			populateCustomAttrsAndAttrs(attrs, span)

			assert.Equal(t, testCase.wantDBName, span.DBName)
			assert.Equal(t, testCase.wantMethod, span.HttpMethod)
		})
	}
}

func TestPopulateCustomAttrsAndAttrsStatusDoesNotDependOnAttributeOrder(t *testing.T) {
	type attr struct {
		name  string
		value any
	}
	testCases := []struct {
		name       string
		attrs      []attr
		wantStatus string
	}{
		{
			name:       "EmptyHTTPStatus_GRPCStatus",
			attrs:      []attr{{"http.response.status_code", ""}, {"rpc.grpc.status_code", "14"}},
			wantStatus: "14",
		},
		{
			name:       "HTTPStatusAndGRPCStatus_GRPCStatusWins",
			attrs:      []attr{{"http.response.status_code", 503}, {"rpc.grpc.status_code", 4}},
			wantStatus: "4",
		},
		{
			name:       "HTTPStatusAndGRPCStatusOK_GRPCStatusWins",
			attrs:      []attr{{"http.response.status_code", 200}, {"rpc.grpc.status_code", 0}},
			wantStatus: "0",
		},
		{
			name:       "OldHTTPStatusAndGRPCStatus_GRPCStatusWins",
			attrs:      []attr{{"http.status_code", "502"}, {"rpc.grpc.status_code", "13"}},
			wantStatus: "13",
		},
		{
			name:       "EmptyGRPCStatus_HTTPStatus",
			attrs:      []attr{{"rpc.grpc.status_code", ""}, {"http.response.status_code", 404}},
			wantStatus: "404",
		},
		{
			name:       "HTTPStatusAndJSONRPCErrorCode_JSONRPCErrorCodeWins",
			attrs:      []attr{{"http.response.status_code", 200}, {"rpc.jsonrpc.error_code", "-32601"}},
			wantStatus: "-32601",
		},
		{
			name:       "HTTPStatusAndIntegerJSONRPCErrorCode_JSONRPCErrorCodeWins",
			attrs:      []attr{{"http.response.status_code", 200}, {"rpc.jsonrpc.error_code", -32700}},
			wantStatus: "-32700",
		},
		{
			name:       "OnlyIntegerJSONRPCErrorCode",
			attrs:      []attr{{"rpc.jsonrpc.error_code", -32000}},
			wantStatus: "-32000",
		},
		{
			name:       "EmptyJSONRPCErrorCode_HTTPStatus",
			attrs:      []attr{{"rpc.jsonrpc.error_code", ""}, {"http.response.status_code", "429"}},
			wantStatus: "429",
		},
		{
			name:       "RPCStatus",
			attrs:      []attr{{"rpc.status_code", "UNAVAILABLE"}},
			wantStatus: "UNAVAILABLE",
		},
		{
			name:       "RPCResponseStatus",
			attrs:      []attr{{"rpc.response.status_code", "DEADLINE_EXCEEDED"}},
			wantStatus: "DEADLINE_EXCEEDED",
		},
		{
			name:       "RPCStatusAndRPCResponseStatus_RPCStatusWins",
			attrs:      []attr{{"rpc.status_code", "NOT_FOUND"}, {"rpc.response.status_code", "INTERNAL"}},
			wantStatus: "NOT_FOUND",
		},
		{
			name:       "EmptyRPCStatus_RPCResponseStatus",
			attrs:      []attr{{"rpc.status_code", ""}, {"rpc.response.status_code", "ABORTED"}},
			wantStatus: "ABORTED",
		},
		{
			name:       "HTTPStatusAndRPCStatus_RPCStatusWins",
			attrs:      []attr{{"http.response.status_code", 200}, {"rpc.status_code", "RESOURCE_EXHAUSTED"}},
			wantStatus: "RESOURCE_EXHAUSTED",
		},
		{
			name:       "HTTPStatusAndRPCResponseStatus_RPCResponseStatusWins",
			attrs:      []attr{{"http.status_code", 200}, {"rpc.response.status_code", "PERMISSION_DENIED"}},
			wantStatus: "PERMISSION_DENIED",
		},
		{
			name:       "GRPCStatusAndRPCResponseStatus_RPCResponseStatusWins",
			attrs:      []attr{{"rpc.grpc.status_code", 14}, {"rpc.response.status_code", "UNAVAILABLE"}},
			wantStatus: "UNAVAILABLE",
		},
		{
			name:       "EmptyRPCStatus_GRPCStatus",
			attrs:      []attr{{"rpc.status_code", ""}, {"rpc.grpc.status_code", 5}},
			wantStatus: "5",
		},
		{
			name:       "JSONRPCErrorCodeInRPCStatus",
			attrs:      []attr{{"rpc.status_code", "-32602"}, {"http.response.status_code", 200}},
			wantStatus: "-32602",
		},
		{
			name:       "EmptyGRPCStatus_JSONRPCErrorCode",
			attrs:      []attr{{"rpc.grpc.status_code", ""}, {"rpc.jsonrpc.error_code", -32603}},
			wantStatus: "-32603",
		},
		{
			name:       "EmptyRPCStatusAndHTTPStatus_HTTPStatus",
			attrs:      []attr{{"rpc.response.status_code", ""}, {"http.response.status_code", 502}},
			wantStatus: "502",
		},
		{
			name:       "EmptyHTTPStatusAndEmptyGRPCStatus_Zero",
			attrs:      []attr{{"http.response.status_code", ""}, {"rpc.grpc.status_code", ""}},
			wantStatus: "0",
		},
		{
			name:       "OnlyEmptyHTTPStatus_Zero",
			attrs:      []attr{{"http.response.status_code", ""}},
			wantStatus: "0",
		},
		{
			name:       "OnlyEmptyGRPCStatus_Zero",
			attrs:      []attr{{"rpc.grpc.status_code", ""}},
			wantStatus: "0",
		},
	}

	for _, testCase := range testCases {
		for _, order := range []string{"AsListed", "Reversed"} {
			t.Run(testCase.name+"_"+order, func(t *testing.T) {
				attrs := pcommon.NewMap()
				for i := range testCase.attrs {
					a := testCase.attrs[i]
					if order == "Reversed" {
						a = testCase.attrs[len(testCase.attrs)-1-i]
					}
					require.NoError(t, attrs.PutEmpty(a.name).FromRaw(a.value))
				}
				span := &SpanV3{Kind: 3}

				populateCustomAttrsAndAttrs(attrs, span)

				assert.Equal(t, testCase.wantStatus, span.ResponseStatusCode)
			})
		}
	}
}

func TestPopulateCustomAttrsAndAttrsURLHostDoesNotDependOnAttributeOrder(t *testing.T) {
	testCases := []struct {
		name                string
		kind                int8
		attrs               [][2]string
		wantHTTPURL         string
		wantExternalHTTPURL string
		wantHTTPHost        string
	}{
		{
			name:                "URLFullWithNoHost_HostFromHTTPURL",
			kind:                3,
			attrs:               [][2]string{{"url.full", "/checkout"}, {"http.url", "https://orders.example/x"}},
			wantHTTPURL:         "/checkout",
			wantExternalHTTPURL: "orders.example",
			wantHTTPHost:        "orders.example",
		},
		{
			name:                "URLFullThatDoesNotParse_HostFromHTTPURL",
			kind:                3,
			attrs:               [][2]string{{"url.full", "http://[::1"}, {"http.url", "https://stock.example:8443/x"}},
			wantHTTPURL:         "http://[::1",
			wantExternalHTTPURL: "stock.example",
			wantHTTPHost:        "stock.example",
		},
		{
			name:                "EmptyURLFull_HostFromHTTPURL",
			kind:                3,
			attrs:               [][2]string{{"url.full", ""}, {"http.url", "https://tax.example/rate"}},
			wantHTTPURL:         "https://tax.example/rate",
			wantExternalHTTPURL: "tax.example",
			wantHTTPHost:        "tax.example",
		},
		{
			name:                "HTTPURLWithNoHost_HostFromURLFull",
			kind:                3,
			attrs:               [][2]string{{"url.full", "https://pay.example/charge"}, {"http.url", "/charge"}},
			wantHTTPURL:         "https://pay.example/charge",
			wantExternalHTTPURL: "pay.example",
			wantHTTPHost:        "pay.example",
		},
		{
			name:                "BothURLsWithHost_HostFromURLFull",
			kind:                3,
			attrs:               [][2]string{{"url.full", "https://new.example/a"}, {"http.url", "https://old.example/a"}},
			wantHTTPURL:         "https://new.example/a",
			wantExternalHTTPURL: "new.example",
			wantHTTPHost:        "new.example",
		},
		{
			name:                "BothURLsWithNoHost_EmptyHost",
			kind:                3,
			attrs:               [][2]string{{"url.full", "/a"}, {"http.url", "/b"}},
			wantHTTPURL:         "/a",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
		{
			name:                "URLFullThatDoesNotParseAndHTTPURLWithNoHost_URLText",
			kind:                3,
			attrs:               [][2]string{{"url.full", "http://[::1"}, {"http.url", "/b"}},
			wantHTTPURL:         "http://[::1",
			wantExternalHTTPURL: "http://[::1",
			wantHTTPHost:        "http://[::1",
		},
		{
			name:                "OnlyURLThatDoesNotParse_URLText",
			kind:                3,
			attrs:               [][2]string{{"http.url", "http://[::1"}},
			wantHTTPURL:         "http://[::1",
			wantExternalHTTPURL: "http://[::1",
			wantHTTPHost:        "http://[::1",
		},
		{
			name:                "URLFullWithNoHostAndHostName_HostNameKept",
			kind:                3,
			attrs:               [][2]string{{"url.full", "/checkout"}, {"http.url", "https://orders.example/x"}, {"server.address", "gateway.example"}},
			wantHTTPURL:         "/checkout",
			wantExternalHTTPURL: "orders.example",
			wantHTTPHost:        "gateway.example",
		},
		{
			name:                "UpperCaseSchemeURLFull_ItsHost",
			kind:                3,
			attrs:               [][2]string{{"url.full", "HTTPS://ship.example/x"}, {"http.url", "https://legacy.example/y"}},
			wantHTTPURL:         "HTTPS://ship.example/x",
			wantExternalHTTPURL: "ship.example",
			wantHTTPHost:        "ship.example",
		},
		{
			name:                "NoSchemeURL_ItsHost",
			kind:                3,
			attrs:               [][2]string{{"http.url", "cache.example:8443/get"}},
			wantHTTPURL:         "cache.example:8443/get",
			wantExternalHTTPURL: "cache.example",
			wantHTTPHost:        "cache.example",
		},
		{
			name:                "URLFullWithPortAndNoHostName_HostFromHTTPURL",
			kind:                3,
			attrs:               [][2]string{{"url.full", "https://:443/x"}, {"http.url", "https://refund.example/x"}},
			wantHTTPURL:         "https://:443/x",
			wantExternalHTTPURL: "refund.example",
			wantHTTPHost:        "refund.example",
		},
		{
			name:                "OnlyTextThatIsNotAURL_EmptyHost",
			kind:                3,
			attrs:               [][2]string{{"http.url", "not a url"}},
			wantHTTPURL:         "not a url",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
		{
			name:                "NotAClientSpan_NoHostFromURL",
			kind:                2,
			attrs:               [][2]string{{"url.full", "/checkout"}, {"http.url", "https://orders.example/x"}},
			wantHTTPURL:         "/checkout",
			wantExternalHTTPURL: "",
			wantHTTPHost:        "",
		},
	}

	for _, testCase := range testCases {
		for _, order := range []string{"AsListed", "Reversed"} {
			t.Run(testCase.name+"_"+order, func(t *testing.T) {
				attrs := pcommon.NewMap()
				for i := range testCase.attrs {
					a := testCase.attrs[i]
					if order == "Reversed" {
						a = testCase.attrs[len(testCase.attrs)-1-i]
					}
					attrs.PutStr(a[0], a[1])
				}
				span := &SpanV3{Kind: testCase.kind}

				populateCustomAttrsAndAttrs(attrs, span)

				assert.Equal(t, testCase.wantHTTPURL, span.HttpUrl)
				assert.Equal(t, testCase.wantExternalHTTPURL, span.ExternalHttpUrl)
				assert.Equal(t, testCase.wantHTTPHost, span.HttpHost)
			})
		}
	}
}

func TestPopulateCustomAttrsAndAttrsHTTPHostFromAListHeader(t *testing.T) {
	type attr struct {
		name  string
		value any
	}
	testCases := []struct {
		name     string
		attrs    []attr
		wantHost string
	}{
		{
			name:     "ListHeader",
			attrs:    []attr{{"http.request.header.host", []any{"shop.example"}}},
			wantHost: "shop.example",
		},
		{
			name:     "ListHeaderBeforePeerName",
			attrs:    []attr{{"http.request.header.host", []any{"cart.example"}}, {"net.peer.name", "10.4.0.7"}},
			wantHost: "cart.example",
		},
		{
			name:     "EmptyListHeader_PeerName",
			attrs:    []attr{{"http.request.header.host", []any{}}, {"net.peer.name", "peer.example"}},
			wantHost: "peer.example",
		},
		{
			name:     "ListHeaderOfEmptyStrings_PeerName",
			attrs:    []attr{{"http.request.header.host", []any{"", ""}}, {"net.peer.name", "ledger.example"}},
			wantHost: "ledger.example",
		},
		{
			name:     "ListHeaderWithEmptyFirstValue_SecondValue",
			attrs:    []attr{{"http.request.header.host", []any{"", "edge.example"}}},
			wantHost: "edge.example",
		},
		{
			name:     "ServerAddressBeforeListHeader",
			attrs:    []attr{{"server.address", "api.example"}, {"http.request.header.host", []any{"lb.example"}}},
			wantHost: "api.example",
		},
		{
			name:     "TextHeader",
			attrs:    []attr{{"http.request.header.host", "text.example"}, {"net.peer.name", "10.4.0.9"}},
			wantHost: "text.example",
		},
		{
			name:     "EmptyServerAddress_ListHeader",
			attrs:    []attr{{"server.address", ""}, {"http.request.header.host", []any{"mail.example"}}},
			wantHost: "mail.example",
		},
	}

	for _, testCase := range testCases {
		for _, order := range []string{"AsListed", "Reversed"} {
			t.Run(testCase.name+"_"+order, func(t *testing.T) {
				attrs := pcommon.NewMap()
				for i := range testCase.attrs {
					a := testCase.attrs[i]
					if order == "Reversed" {
						a = testCase.attrs[len(testCase.attrs)-1-i]
					}
					require.NoError(t, attrs.PutEmpty(a.name).FromRaw(a.value))
				}
				span := &SpanV3{Kind: 2}

				populateCustomAttrsAndAttrs(attrs, span)

				assert.Equal(t, testCase.wantHost, span.HttpHost)
			})
		}
	}
}
