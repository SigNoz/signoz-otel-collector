package clickhousetracesexporter

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/goccy/go-json"

	"github.com/SigNoz/signoz-otel-collector/internal/common/semconvfamilies"
	"github.com/SigNoz/signoz-otel-collector/internal/common/spanurl"
	"github.com/SigNoz/signoz-otel-collector/pkg/metering"
	tracesschema "github.com/SigNoz/signoz-otel-collector/pkg/schema/traces"
	"github.com/SigNoz/signoz-otel-collector/usage"
	"github.com/SigNoz/signoz-otel-collector/utils"
	"github.com/SigNoz/signoz-otel-collector/utils/fingerprint"
	"github.com/SigNoz/signoz-otel-collector/utils/flatten"
	"github.com/google/uuid"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	conventions "go.opentelemetry.io/otel/semconv/v1.27.0"
	"go.uber.org/zap"
)

var possibleHostAttrs = []string{
	"server.address", "http.host", "client.address",
	"http.request.header.host", "net.peer.name",
}

// The current names of the RPC status, in the order to try them. The value is
// text, for example UNAVAILABLE, and not the number of the old gRPC name.
var rpcStatusCodeNames = []string{"rpc.status_code", "rpc.response.status_code"}

// The families that every span is read for. They are resolved here and not
// for each span.
var (
	httpStatusCodeNames = semconvfamilies.Members("http.response.status_code")
	urlNames            = semconvfamilies.Members("url.full")
	httpMethodNames     = semconvfamilies.Members("http.request.method")
	dbNamespaceNames    = semconvfamilies.Members("db.namespace")
	dbOperationNames    = semconvfamilies.Members("db.operation.name")
)

func makeJaegerProtoReferences(
	links ptrace.SpanLinkSlice,
	parentSpanID pcommon.SpanID,
	traceID pcommon.TraceID,
) ([]OtelSpanRef, error) {

	parentSpanIDSet := len([8]byte(parentSpanID)) != 0
	if !parentSpanIDSet && links.Len() == 0 {
		return nil, nil
	}

	refsCount := links.Len()
	if parentSpanIDSet {
		refsCount++
	}

	refs := make([]OtelSpanRef, 0, refsCount)

	// Put parent span ID at the first place because usually backends look for it
	// as the first CHILD_OF item in the model.SpanRef slice.
	if parentSpanIDSet {

		refs = append(refs, OtelSpanRef{
			TraceId: utils.TraceIDToHexOrEmptyString(traceID),
			SpanId:  utils.SpanIDToHexOrEmptyString(parentSpanID),
			RefType: "CHILD_OF",
		})
	}

	for i := 0; i < links.Len(); i++ {
		link := links.At(i)

		refs = append(refs, OtelSpanRef{
			TraceId: utils.TraceIDToHexOrEmptyString(link.TraceID()),
			SpanId:  utils.SpanIDToHexOrEmptyString(link.SpanID()),

			// Since Jaeger RefType is not captured in internal data,
			// use SpanRefType_FOLLOWS_FROM by default.
			// SpanRefType_CHILD_OF supposed to be set only from parentSpanID.
			RefType: "FOLLOWS_FROM",
		})
	}

	return refs, nil
}

// ServiceNameForResource gets the service name for a specified Resource.
// TODO: Find a better package for this function.
func ServiceNameForResource(resource pcommon.Resource) string {

	service, found := resource.Attributes().Get(string(conventions.ServiceNameKey))
	if !found {
		return "<nil-service-name>"
	}

	return service.Str()
}

func populateCustomAttrsAndAttrs(attributes pcommon.Map, span *SpanV3) {
	// An RPC status says more than the HTTP status of its transport, so an
	// RPC status that has a value is kept when the span has both.
	rpcStatusHasValue := false
	if v, ok := semconvfamilies.Value(rpcStatusCodeNames, attributes); ok && v.AsString() != "" {
		span.ResponseStatusCode = v.AsString()
		rpcStatusHasValue = true
	}
	// The old names are read in a fixed order, so the result does not depend
	// on the order of the attributes. A name with no value does not hide the
	// next name.
	if v, ok := attributes.Get("rpc.grpc.status_code"); ok && !rpcStatusHasValue {
		// Handle both string/int status code in GRPC spans.
		statusString, err := strconv.Atoi(v.Str())
		statusInt := v.Int()
		if err == nil && statusString != 0 {
			statusInt = int64(statusString)
		}
		span.ResponseStatusCode = strconv.FormatInt(statusInt, 10)
		rpcStatusHasValue = v.Type() != pcommon.ValueTypeStr || v.Str() != ""
	}
	if v, ok := attributes.Get("rpc.jsonrpc.error_code"); ok && !rpcStatusHasValue {
		// The convention defines this code as an integer.
		span.ResponseStatusCode = v.AsString()
		rpcStatusHasValue = v.AsString() != ""
	}

	if value, ok := semconvfamilies.Value(httpStatusCodeNames, attributes); ok && !rpcStatusHasValue {
		// Handle both string/int HTTP status codes.
		statusString, err := strconv.Atoi(value.Str())
		statusInt := value.Int()
		if err == nil && statusString != 0 {
			statusInt = int64(statusString)
		}
		span.ResponseStatusCode = strconv.FormatInt(statusInt, 10)
	}

	for _, name := range possibleHostAttrs {
		value, ok := attributes.Get(name)
		if !ok {
			continue
		}
		host := value.Str()
		// The convention defines http.request.header.host as a list of strings.
		if value.Type() == pcommon.ValueTypeSlice {
			for i := 0; i < value.Slice().Len() && host == ""; i++ {
				host = value.Slice().At(i).Str()
			}
		}
		if host != "" {
			span.HttpHost = host
			break
		}
	}
	if value, ok := semconvfamilies.Value(urlNames, attributes); ok {
		span.HttpUrl = value.Str()
		if span.Kind == 3 {
			// The first URL name that has a host gives the host, so a URL
			// with no host does not hide the host of the other URL name.
			host, hostFound := "", false
			for _, name := range urlNames {
				candidate, ok := attributes.Get(name)
				if !ok {
					continue
				}
				if parsedURL, err := spanurl.Parse(candidate.Str()); err == nil && parsedURL.Hostname() != "" {
					host, hostFound = parsedURL.Hostname(), true
					break
				}
			}
			if !hostFound {
				host = value.Str()
				if parsedURL, err := url.Parse(host); err == nil {
					host = parsedURL.Hostname()
				}
			}
			span.ExternalHttpUrl = host
			if span.HttpHost == "" { // skip override if already set using possibleHostAttrs
				span.HttpHost = host
			}
		}
	}
	if value, ok := semconvfamilies.Value(httpMethodNames, attributes); ok {
		span.HttpMethod = value.Str()
		if span.Kind == 3 {
			span.ExternalHttpMethod = value.Str()
		}
	}
	if value, ok := semconvfamilies.Value(dbNamespaceNames, attributes); ok {
		span.DBName = value.Str()
	}
	if value, ok := semconvfamilies.Value(dbOperationNames, attributes); ok {
		span.DBOperation = value.Str()
	}

}

func populateEventsV3(events ptrace.SpanEventSlice, span *SpanV3, lowCardinalExceptionGrouping bool) {
	for i := 0; i < events.Len(); i++ {
		event := Event{}
		event.Name = events.At(i).Name()
		event.TimeUnixNano = uint64(events.At(i).Timestamp())
		event.AttributeMap = map[string]string{}
		event.IsError = false
		events.At(i).Attributes().Range(func(k string, v pcommon.Value) bool {
			event.AttributeMap[k] = v.AsString()
			return true
		})
		errorEvent := ErrorEvent{}
		if tracesschema.IsExceptionEvent(event.Name) {
			event.IsError = true
			errorEvent.Event = event
			uuidWithHyphen := uuid.New()
			uuid := strings.ReplaceAll(uuidWithHyphen.String(), "-", "")
			errorEvent.ErrorID = uuid
			var hash [16]byte
			if lowCardinalExceptionGrouping {
				hash = md5.Sum([]byte(span.ServiceName + errorEvent.Event.AttributeMap["exception.type"]))
			} else {
				hash = md5.Sum([]byte(span.ServiceName + errorEvent.Event.AttributeMap["exception.type"] + errorEvent.Event.AttributeMap["exception.message"]))
			}
			errorEvent.ErrorGroupID = fmt.Sprintf("%x", hash)
		}
		stringEvent, _ := json.Marshal(event)
		span.Events = append(span.Events, string(stringEvent))
		span.ErrorEvents = append(span.ErrorEvents, errorEvent)
	}
}

// getAttributesJSON serializes span attributes, alternative is to typecast
// each attribute since the slice of any can't be inserted.
func getAttributesJSON(attrs map[string]any, traceID pcommon.TraceID, spanID pcommon.SpanID) string {
	if len(attrs) == 0 {
		return "{}"
	}
	b, err := json.Marshal(attrs)
	if err != nil {
		zap.S().Warn("failed to marshal span attributes to json, storing empty object",
			zap.Error(err),
			zap.String("event_trace_id", utils.TraceIDToHexOrEmptyString(traceID)),
			zap.String("event_span_id", utils.SpanIDToHexOrEmptyString(spanID)),
		)
		return "{}"
	}
	return string(b)
}

type attributesData struct {
	StringMap      map[string]string
	NumberMap      map[string]float64
	BoolMap        map[string]bool
	SpanAttributes []SpanAttribute
}

func (attrMap *attributesData) add(key string, value pcommon.Value) {
	spanAttribute := SpanAttribute{
		Key:      key,
		TagType:  "tag",
		IsColumn: false,
	}

	if value.Type() == pcommon.ValueTypeDouble {
		if utils.IsValidFloat(value.Double()) {
			attrMap.NumberMap[key] = value.Double()
			spanAttribute.NumberValue = value.Double()
			spanAttribute.DataType = "float64"
		} else {
			zap.S().Warn("NaN value in tag map, skipping key: ", zap.String("key", key))
			return
		}
	} else if value.Type() == pcommon.ValueTypeInt {
		attrMap.NumberMap[key] = float64(value.Int())
		spanAttribute.NumberValue = float64(value.Int())
		spanAttribute.DataType = "float64"
	} else if value.Type() == pcommon.ValueTypeBool {
		attrMap.BoolMap[key] = value.Bool()
		spanAttribute.DataType = "bool"
	} else if value.Type() == pcommon.ValueTypeMap {
		// flatten map
		result := flatten.FlattenJSON(value.Map().AsRaw(), key)
		for tempKey, tempVal := range result {
			tSpanAttribute := SpanAttribute{
				Key:      tempKey,
				TagType:  "tag",
				IsColumn: false,
			}
			switch tempVal := tempVal.(type) {
			case string:
				attrMap.StringMap[tempKey] = tempVal
				tSpanAttribute.StringValue = tempVal
				tSpanAttribute.DataType = "string"
			case float64:
				if utils.IsValidFloat(tempVal) {
					attrMap.NumberMap[tempKey] = tempVal
					tSpanAttribute.NumberValue = tempVal
					tSpanAttribute.DataType = "float64"
				} else {
					zap.S().Warn("NaN value in tag map, skipping key: ", zap.String("key", tempKey))
					continue
				}
			case bool:
				attrMap.BoolMap[tempKey] = tempVal
				tSpanAttribute.DataType = "bool"
			}
			attrMap.SpanAttributes = append(attrMap.SpanAttributes, tSpanAttribute)
		}
		return
	} else {
		attrMap.StringMap[key] = value.AsString()
		spanAttribute.StringValue = value.AsString()
		spanAttribute.DataType = "string"
	}
	attrMap.SpanAttributes = append(attrMap.SpanAttributes, spanAttribute)
}

// billableNumberAttributes returns attrs without LLM pricing costs. Most spans
// carry none, so the input map is returned as is and only copied when a cost key is present.
func billableNumberAttributes(attrs map[string]float64) map[string]float64 {
	hasExcluded := false
	for k := range attrs {
		if metering.ExcludeSigNozLLMPricingSpanAttrs.MatchString(k) {
			hasExcluded = true
			break
		}
	}
	if !hasExcluded {
		return attrs
	}
	billable := make(map[string]float64, len(attrs))
	for k, v := range attrs {
		if !metering.ExcludeSigNozLLMPricingSpanAttrs.MatchString(k) {
			billable[k] = v
		}
	}
	return billable
}

func newStructuredSpanV3(bucketStart uint64, fingerprint string, otelSpan ptrace.Span, ServiceName string, resource pcommon.Resource, scope pcommon.InstrumentationScope, config storageConfig, promotedPaths map[string]struct{}) (*SpanV3, error) {
	durationNano := uint64(otelSpan.EndTimestamp() - otelSpan.StartTimestamp())

	isRemote := "unknown"
	flags := otelSpan.Flags()
	if flags&hasIsRemoteMask != 0 {
		isRemote = "no"
		if flags&isRemoteMask != 0 {
			isRemote = "yes"
		}
	}

	attrMap := attributesData{
		StringMap:      make(map[string]string),
		NumberMap:      make(map[string]float64),
		BoolMap:        make(map[string]bool),
		SpanAttributes: []SpanAttribute{},
	}

	resourceAttrs := map[string]string{}
	billableResourceAttrs := map[string]string{}

	otelSpan.Attributes().Range(func(k string, v pcommon.Value) bool {
		attrMap.add(k, v)
		return true

	})

	resource.Attributes().Range(func(k string, v pcommon.Value) bool {
		isBillable := !metering.ExcludeSigNozWorkspaceResourceAttrs.MatchString(k)
		if v.Type() == pcommon.ValueTypeMap {
			result := flatten.FlattenJSON(v.Map().AsRaw(), k)
			for tempKey, tempVal := range result {
				strVal := fmt.Sprintf("%v", tempVal)
				resourceAttrs[tempKey] = strVal
				if isBillable {
					billableResourceAttrs[tempKey] = strVal
				}
				attrMap.SpanAttributes = append(attrMap.SpanAttributes, SpanAttribute{
					Key:         tempKey,
					TagType:     "resource",
					IsColumn:    false,
					StringValue: strVal,
					DataType:    "string",
				})
			}
		} else {
			resourceAttrs[k] = v.AsString()
			if isBillable {
				billableResourceAttrs[k] = v.AsString()
			}
			attrMap.SpanAttributes = append(attrMap.SpanAttributes, SpanAttribute{
				Key:         k,
				TagType:     "resource",
				IsColumn:    false,
				StringValue: v.AsString(),
				DataType:    "string",
			})
		}
		return true

	})

	instrumentationScope := NewInstrumentationScope(scope)
	attrMap.SpanAttributes = append(attrMap.SpanAttributes, instrumentationScope.GetSpanAttributes()...)

	references, _ := makeJaegerProtoReferences(otelSpan.Links(), otelSpan.ParentSpanID(), otelSpan.TraceID())
	referencesBytes, _ := json.Marshal(references)

	tenant := usage.GetTenantNameFromResource()

	attrsRaw := otelSpan.Attributes().AsRaw()
	// handling NaN/Inf double, which breaks encoding/json marshal, failing the whole map.
	utils.SanitizeJSON(attrsRaw)
	attributesJSON := getAttributesJSON(attrsRaw, otelSpan.TraceID(), otelSpan.SpanID())

	billableNumberAttrs := billableNumberAttributes(attrMap.NumberMap)

	span := &SpanV3{
		TsBucketStart: bucketStart,
		FingerPrint:   fingerprint,

		StartTimeUnixNano: uint64(otelSpan.StartTimestamp()),

		TraceId:      utils.TraceIDToHexOrEmptyString(otelSpan.TraceID()),
		SpanId:       utils.SpanIDToHexOrEmptyString(otelSpan.SpanID()),
		TraceState:   otelSpan.TraceState().AsRaw(),
		ParentSpanId: utils.SpanIDToHexOrEmptyString(otelSpan.ParentSpanID()),
		Flags:        otelSpan.Flags(),

		Name: otelSpan.Name(),

		Kind:     int8(otelSpan.Kind()),
		SpanKind: otelSpan.Kind().String(),

		DurationNano: durationNano,

		StatusCode:       int16(otelSpan.Status().Code()),
		StatusMessage:    otelSpan.Status().Message(),
		StatusCodeString: otelSpan.Status().Code().String(),

		AttributeString:          attrMap.StringMap,
		AttributesNumber:         attrMap.NumberMap,
		BillableAttributesNumber: billableNumberAttrs,
		AttributesBool:           attrMap.BoolMap,
		Attributes:               attributesJSON,
		AttributesPromoted:       getAttributesJSON(utils.BuildPromotedPaths(attrsRaw, promotedPaths), otelSpan.TraceID(), otelSpan.SpanID()),

		ResourcesString:         resourceAttrs,
		BillableResourcesString: billableResourceAttrs,

		Scope: instrumentationScope,

		ServiceName: ServiceName,

		IsRemote: isRemote,

		Tenant: &tenant,

		References:     string(referencesBytes),
		SpanAttributes: attrMap.SpanAttributes,
	}

	if otelSpan.Status().Code() == ptrace.StatusCodeError {
		span.HasError = true
	}

	populateCustomAttrsAndAttrs(otelSpan.Attributes(), span)
	populateEventsV3(otelSpan.Events(), span, config.lowCardinalExceptionGrouping)
	return span, nil
}

// traceDataPusher implements OTEL exporterhelper.traceDataPusher

func tsBucket(ts int64, bucketSize int64) int64 {
	return (int64(ts) / int64(bucketSize)) * int64(bucketSize)
}

func (s *clickhouseTracesExporter) pushTraceDataV3(ctx context.Context, td ptrace.Traces) error {
	s.wg.Add(1)
	defer s.wg.Done()

	resourcesSeen := map[int64]map[string]string{}

	select {
	case <-s.closeChan:
		return errors.New("shutdown has been called")
	default:
		rss := td.ResourceSpans()
		var batchOfSpans []*SpanV3
		promotedPaths := s.Writer.promotedAttributePaths.Load().(map[string]struct{})

		count := 0
		size := 0
		metrics := map[string]usage.Metric{}
		for i := 0; i < rss.Len(); i++ {
			rs := rss.At(i)

			serviceName := ServiceNameForResource(rs.Resource())

			// convert this to a string
			stringMap := make(map[string]string, len(rs.Resource().Attributes().AsRaw()))
			rs.Resource().Attributes().Range(func(k string, v pcommon.Value) bool {
				stringMap[k] = v.AsString()
				return true
			})
			serializedRes, err := json.Marshal(stringMap)
			if err != nil {
				return fmt.Errorf("couldn't serialize trace resource JSON: %w", err)
			}
			resourceJson := string(serializedRes)

			for j := 0; j < rs.ScopeSpans().Len(); j++ {
				ils := rs.ScopeSpans().At(j)
				scope := ils.Scope()
				spans := ils.Spans()

				for k := 0; k < spans.Len(); k++ {
					span := spans.At(k)

					lBucketStart := tsBucket(int64(span.StartTimestamp()/1000000000), distributedTracesResourceV2Seconds)
					if _, exists := resourcesSeen[int64(lBucketStart)]; !exists {
						resourcesSeen[int64(lBucketStart)] = map[string]string{}
					}
					fp, exists := resourcesSeen[int64(lBucketStart)][resourceJson]
					if !exists {
						fp = fingerprint.CalculateFingerprint(rs.Resource().Attributes().AsRaw(), fingerprint.ResourceHierarchy())
						resourcesSeen[int64(lBucketStart)][resourceJson] = fp
					}

					structuredSpan, err := newStructuredSpanV3(uint64(lBucketStart), fp, span, serviceName, rs.Resource(), scope, s.config, promotedPaths)
					if err != nil {
						return fmt.Errorf("failed to create newStructuredSpanV3: %w", err)
					}
					batchOfSpans = append(batchOfSpans, structuredSpan)

					serializedStructuredSpan, err := json.Marshal(structuredSpan)
					if err != nil {
						return fmt.Errorf("failed to marshal structured span: %w", err)
					}
					size += len(serializedStructuredSpan)
					count += 1
				}
			}
		}

		usage.AddMetric(metrics, "default", int64(count), int64(size))

		err := s.Writer.WriteBatchOfSpansV3(ctx, batchOfSpans, metrics)
		if err != nil {
			return fmt.Errorf("error in writing spans to clickhouse: %w", err)
		}

		// write the resources
		err = s.Writer.WriteResourcesV3(ctx, resourcesSeen)
		if err != nil {
			return fmt.Errorf("error in writing resources to clickhouse: %w", err)
		}

		return nil
	}
}
