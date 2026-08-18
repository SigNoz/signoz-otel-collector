// Copyright The OpenTelemetry Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package signozspanmetricsprocessor

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.uber.org/zap/zaptest"
)

func TestGetDimensionValueResolvesDeploymentEnvironment(t *testing.T) {
	testCases := []struct {
		name      string
		requested string
		span      map[string]any
		resource  map[string]any
		want      string
	}{
		{
			name:      "CurrentRequested_CurrentOnly",
			requested: "deployment.environment.name",
			resource:  map[string]any{"deployment.environment.name": "production"},
			want:      "production",
		},
		{
			name:      "CurrentRequested_OldOnly",
			requested: "deployment.environment.name",
			resource:  map[string]any{"deployment.environment": "staging"},
			want:      "staging",
		},
		{
			name:      "OldRequested_CurrentOnly",
			requested: "deployment.environment",
			resource:  map[string]any{"deployment.environment.name": "canary"},
			want:      "canary",
		},
		{
			name:      "CurrentRequested_BothNames_CurrentWins",
			requested: "deployment.environment.name",
			resource: map[string]any{
				"deployment.environment.name": "eu-production",
				"deployment.environment":      "eu-staging",
			},
			want: "eu-production",
		},
		{
			name:      "CurrentRequested_OldOnSpan_CurrentOnResourceWins",
			requested: "deployment.environment.name",
			span:      map[string]any{"deployment.environment": "dev"},
			resource:  map[string]any{"deployment.environment.name": "qa"},
			want:      "qa",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			spanAttr := pcommon.NewMap()
			require.NoError(t, spanAttr.FromRaw(testCase.span))
			resourceAttr := pcommon.NewMap()
			require.NoError(t, resourceAttr.FromRaw(testCase.resource))

			value, ok := getDimensionValue(dimension{name: testCase.requested}, spanAttr, resourceAttr)
			require.True(t, ok)
			assert.Equal(t, testCase.want, value.Str())
		})
	}
}

func TestGetDimensionValueWithResourceTracksAnOldNameOnTheResource(t *testing.T) {
	spanAttr := pcommon.NewMap()
	spanAttr.PutStr("deployment.environment.name", "production")
	resourceAttr := pcommon.NewMap()
	resourceAttr.PutStr("deployment.environment", "staging")

	value, ok, foundInResource := getDimensionValueWithResource(
		dimension{name: "deployment.environment.name"},
		spanAttr,
		resourceAttr,
	)
	require.True(t, ok)
	assert.True(t, foundInResource)
	assert.Equal(t, "production", value.Str())
}

func TestBuildDimensionKVsKeepsTheConfiguredLabelKey(t *testing.T) {
	testCases := []struct {
		name       string
		configured string
		resource   string
		absent     string
	}{
		{
			name:       "CurrentConfigured_OldOnResource",
			configured: "deployment.environment.name",
			resource:   "deployment.environment",
			absent:     "deployment.environment",
		},
		{
			name:       "OldConfigured_CurrentOnResource",
			configured: "deployment.environment",
			resource:   "deployment.environment.name",
			absent:     "deployment.environment.name",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			processor, err := newProcessor(zaptest.NewLogger(t), "test-instance", NewFactory().CreateDefaultConfig().(*Config), nil)
			require.NoError(t, err)
			resourceAttr := pcommon.NewMap()
			resourceAttr.PutStr(testCase.resource, "production")

			dimensions := processor.buildDimensionKVs(
				"checkout",
				ptrace.NewSpan(),
				[]dimension{{name: testCase.configured}},
				resourceAttr,
			)

			value, ok := dimensions.Get(testCase.configured)
			require.True(t, ok)
			assert.Equal(t, "production", value.Str())
			resourceValue, ok := dimensions.Get(resourcePrefix + testCase.configured)
			require.True(t, ok)
			assert.Equal(t, "production", resourceValue.Str())
			_, exists := dimensions.Get(testCase.absent)
			assert.False(t, exists)
		})
	}
}

func TestDBCallsAcceptBothNamesAndKeepTheLabelKey(t *testing.T) {
	testCases := []struct {
		name  string
		attrs map[string]any
		want  string
	}{
		{
			name:  "OldOnly",
			attrs: map[string]any{"db.system": "redis"},
			want:  "redis",
		},
		{
			name:  "CurrentOnly",
			attrs: map[string]any{"db.system.name": "postgresql"},
			want:  "postgresql",
		},
		{
			name:  "BothNames_CurrentWins",
			attrs: map[string]any{"db.system": "mssql", "db.system.name": "microsoft.sql_server"},
			want:  "microsoft.sql_server",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			processor, err := newProcessor(zaptest.NewLogger(t), "test-instance", NewFactory().CreateDefaultConfig().(*Config), nil)
			require.NoError(t, err)
			span := ptrace.NewSpan()
			span.SetKind(ptrace.SpanKindClient)
			now := time.Now()
			span.SetStartTimestamp(pcommon.NewTimestampFromTime(now))
			span.SetEndTimestamp(pcommon.NewTimestampFromTime(now.Add(time.Millisecond)))
			require.NoError(t, span.Attributes().FromRaw(testCase.attrs))

			processor.aggregateMetricsForSpan("checkout", span, pcommon.NewMap())
			require.Len(t, processor.dbCallHistograms, 1)

			dimensions := processor.buildCustomDimensionKVs("checkout", span, processor.dbCallDimensions, pcommon.NewMap(), nil)
			value, ok := dimensions.Get("db.system")
			require.True(t, ok)
			assert.Equal(t, testCase.want, value.Str())
			_, exists := dimensions.Get("db.system.name")
			assert.False(t, exists)
		})
	}
}

func TestDimensionFamiliesResolveCurrentFirst(t *testing.T) {
	currents := []string{
		"db.namespace",
		"db.operation.name",
		"db.query.text",
		"rpc.system.name",
		"service.peer.name",
		"messaging.destination.name",
		"messaging.operation.type",
		"messaging.consumer.group.name",
		"messaging.client.id",
		"container.runtime.name",
		"code.file.path",
		"code.function.name",
		"code.line.number",
		"http.request.method",
		"http.response.status_code",
		"url.full",
		"url.scheme",
		"user_agent.original",
	}

	for _, current := range currents {
		t.Run(current, func(t *testing.T) {
			members := dimensionMemberNames(current)
			require.GreaterOrEqual(t, len(members), 2)
			assert.Equal(t, current, members[0])

			attributes := pcommon.NewMap()
			attributes.PutStr(members[1], "old")
			value, ok := getDimensionValue(dimension{name: current}, attributes, pcommon.NewMap())
			require.True(t, ok)
			assert.Equal(t, "old", value.Str())

			attributes.PutStr(current, "current")
			value, ok = getDimensionValue(dimension{name: members[1]}, attributes, pcommon.NewMap())
			require.True(t, ok)
			assert.Equal(t, "current", value.Str())

			for _, member := range members {
				assert.Equal(t, members, dimensionMemberNames(member))
			}
		})
	}
}

func TestGetRemoteAddressPrefersCurrentNames(t *testing.T) {
	testCases := []struct {
		name  string
		attrs map[string]any
		want  string
	}{
		{
			name:  "CurrentRPCSystem",
			attrs: map[string]any{"rpc.system.name": "grpc", "rpc.service": "checkout.v1.Cart", "rpc.method": "Get"},
			want:  "checkout.v1.Cart/Get",
		},
		{
			name:  "ServerAddressAndNetPeerName_ServerAddressWins",
			attrs: map[string]any{"net.peer.name": "old-cache", "net.peer.port": "6379", "server.address": "cache", "server.port": "6380"},
			want:  "cache:6380",
		},
		{
			name:  "NetworkPeerAddressAndNetPeerIP_NetworkPeerAddressWins",
			attrs: map[string]any{"net.peer.ip": "10.0.0.1", "network.peer.address": "10.0.0.2"},
			want:  "10.0.0.2",
		},
		{
			name:  "NetSockPeerAddrAndNetPeerIP_NetSockPeerAddrWins",
			attrs: map[string]any{"net.peer.ip": "10.1.0.1", "net.sock.peer.addr": "10.1.0.2"},
			want:  "10.1.0.2",
		},
		{
			name:  "URLFullAndHTTPURL_URLFullWins",
			attrs: map[string]any{"http.url": "https://old.example/cart", "url.full": "https://payments.example/charge"},
			want:  "payments.example",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			span := ptrace.NewSpan()
			require.NoError(t, span.Attributes().FromRaw(testCase.attrs))

			got, ok := getRemoteAddress(span)
			require.True(t, ok)
			assert.Equal(t, testCase.want, got)
		})
	}
}
