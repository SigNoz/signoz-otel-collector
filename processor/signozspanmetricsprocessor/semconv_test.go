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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.uber.org/zap/zaptest"

	"github.com/SigNoz/signoz-otel-collector/internal/common/semconvfamilies"
	"github.com/SigNoz/signoz-otel-collector/processor/signozspanmetricsprocessor/mocks"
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
		{
			name:      "OldRequested_EmptyCurrentOnSpan_OldOnSpan",
			requested: "db.system",
			span:      map[string]any{"db.system.name": "", "db.system": "redis"},
			want:      "redis",
		},
		{
			name:      "CurrentRequested_EmptyCurrentOnResource_OldOnResource",
			requested: "deployment.environment.name",
			resource:  map[string]any{"deployment.environment.name": "", "deployment.environment": "preview"},
			want:      "preview",
		},
		{
			name:      "OldRequested_OnlyEmptyOld_Empty",
			requested: "messaging.operation",
			span:      map[string]any{"messaging.operation": ""},
			want:      "",
		},
		{
			name:      "NoFamily_EmptyOnSpan_SpanWinsOverResource",
			requested: "k8s.namespace.name",
			span:      map[string]any{"k8s.namespace.name": ""},
			resource:  map[string]any{"k8s.namespace.name": "payments"},
			want:      "",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			spanAttr := pcommon.NewMap()
			require.NoError(t, spanAttr.FromRaw(testCase.span))
			resourceAttr := pcommon.NewMap()
			require.NoError(t, resourceAttr.FromRaw(testCase.resource))

			value, ok, _, _ := getDimensionValueWithResource(newDimensions([]Dimension{{Name: testCase.requested}})[0], spanAttr, resourceAttr)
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

	value, ok, resourceValue, foundInResource := getDimensionValueWithResource(
		newDimensions([]Dimension{{Name: "deployment.environment.name"}})[0],
		spanAttr,
		resourceAttr,
	)
	require.True(t, ok)
	require.True(t, foundInResource)
	assert.Equal(t, "production", value.Str())
	assert.Equal(t, "staging", resourceValue.Str())
}

func TestBuildDimensionKVsKeepsTheConfiguredLabelKey(t *testing.T) {
	testCases := []struct {
		name       string
		configured string
		resource   map[string]any
		absent     string
		want       string
	}{
		{
			name:       "CurrentConfigured_OldOnResource",
			configured: "deployment.environment.name",
			resource:   map[string]any{"deployment.environment": "production"},
			absent:     "deployment.environment",
			want:       "production",
		},
		{
			name:       "OldConfigured_CurrentOnResource",
			configured: "deployment.environment",
			resource:   map[string]any{"deployment.environment.name": "canary"},
			absent:     "deployment.environment.name",
			want:       "canary",
		},
		{
			name:       "CurrentConfigured_EmptyCurrentOnResource_OldOnResource",
			configured: "deployment.environment.name",
			resource:   map[string]any{"deployment.environment.name": "", "deployment.environment": "staging"},
			absent:     "deployment.environment",
			want:       "staging",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			processor, err := newProcessor(zaptest.NewLogger(t), "test-instance", NewFactory().CreateDefaultConfig().(*Config), nil)
			require.NoError(t, err)
			resourceAttr := pcommon.NewMap()
			require.NoError(t, resourceAttr.FromRaw(testCase.resource))

			dimensions := processor.buildDimensionKVs(
				"checkout",
				ptrace.NewSpan(),
				newDimensions([]Dimension{{Name: testCase.configured}}),
				resourceAttr,
			)

			value, ok := dimensions.Get(testCase.configured)
			require.True(t, ok)
			assert.Equal(t, testCase.want, value.Str())
			resourceValue, ok := dimensions.Get(resourcePrefix + testCase.configured)
			require.True(t, ok)
			assert.Equal(t, testCase.want, resourceValue.Str())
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
	testCases := []struct {
		name    string
		current string
	}{
		{name: "DBNamespace", current: "db.namespace"},
		{name: "DBOperationName", current: "db.operation.name"},
		{name: "DBQueryText", current: "db.query.text"},
		{name: "RPCSystemName", current: "rpc.system.name"},
		{name: "ServicePeerName", current: "service.peer.name"},
		{name: "MessagingDestinationName", current: "messaging.destination.name"},
		{name: "MessagingOperationType", current: "messaging.operation.type"},
		{name: "MessagingConsumerGroupName", current: "messaging.consumer.group.name"},
		{name: "MessagingClientID", current: "messaging.client.id"},
		{name: "ContainerRuntimeName", current: "container.runtime.name"},
		{name: "CodeFilePath", current: "code.file.path"},
		{name: "CodeFunctionName", current: "code.function.name"},
		{name: "CodeLineNumber", current: "code.line.number"},
		{name: "HTTPRequestMethod", current: "http.request.method"},
		{name: "HTTPResponseStatusCode", current: "http.response.status_code"},
		{name: "URLFull", current: "url.full"},
		{name: "URLScheme", current: "url.scheme"},
		{name: "UserAgentOriginal", current: "user_agent.original"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			current := testCase.current
			members := semconvfamilies.Members(current)
			require.GreaterOrEqual(t, len(members), 2)
			assert.Equal(t, current, members[0])

			attributes := pcommon.NewMap()
			attributes.PutStr(members[1], "old")
			value, ok, _, _ := getDimensionValueWithResource(newDimensions([]Dimension{{Name: current}})[0], attributes, pcommon.NewMap())
			require.True(t, ok)
			assert.Equal(t, "old", value.Str())

			attributes.PutStr(current, "current")
			value, ok, _, _ = getDimensionValueWithResource(newDimensions([]Dimension{{Name: members[1]}})[0], attributes, pcommon.NewMap())
			require.True(t, ok)
			assert.Equal(t, "current", value.Str())

			for _, member := range members {
				assert.Equal(t, members, semconvfamilies.Members(member))
			}
		})
	}
}

func TestGetRemoteAddress(t *testing.T) {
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
			name:  "ServerAddressAndNetPeerName_NetPeerNameWins",
			attrs: map[string]any{"net.peer.name": "old-cache", "net.peer.port": "6379", "server.address": "cache", "server.port": "6380"},
			want:  "old-cache:6379",
		},
		{
			name:  "ServerAddressWithPortAndNetPeerNameWithNoPort_NoPort",
			attrs: map[string]any{"net.peer.name": "ledger.example", "server.address": "ledger.example", "server.port": 443},
			want:  "ledger.example",
		},
		{
			name:  "NetworkPeerAddressAndNetPeerIP_NetPeerIPWins",
			attrs: map[string]any{"net.peer.ip": "10.0.0.1", "network.peer.address": "10.0.0.2"},
			want:  "10.0.0.1",
		},
		{
			name:  "NetSockPeerAddrAndNetPeerIP_NetPeerIPWins",
			attrs: map[string]any{"net.peer.ip": "10.1.0.1", "net.sock.peer.addr": "10.1.0.2"},
			want:  "10.1.0.1",
		},
		{
			name:  "NetworkPeerAddressAndNetSockPeerAddr_NetSockPeerAddrWins",
			attrs: map[string]any{"net.sock.peer.addr": "10.5.0.3", "network.peer.address": "10.5.0.4"},
			want:  "10.5.0.3",
		},
		{
			name:  "URLFullAndHTTPURL_URLFullWins",
			attrs: map[string]any{"http.url": "https://old.example/cart", "url.full": "https://payments.example/charge"},
			want:  "payments.example",
		},
		{
			name:  "CurrentRPC_QualifiedMethodOnly",
			attrs: map[string]any{"rpc.system.name": "grpc", "rpc.method": "checkout.v1.Cart/Get"},
			want:  "checkout.v1.Cart/Get",
		},
		{
			name:  "CurrentRPC_QualifiedMethodAndOldService_ServiceOnce",
			attrs: map[string]any{"rpc.system.name": "grpc", "rpc.system": "grpc", "rpc.service": "orders.v2.Orders", "rpc.method": "orders.v2.Orders/Place"},
			want:  "orders.v2.Orders/Place",
		},
		{
			name:  "OldRPC_ServiceAndMethod",
			attrs: map[string]any{"rpc.system": "grpc", "rpc.service": "inventory.v1.Stock", "rpc.method": "Reserve"},
			want:  "inventory.v1.Stock/Reserve",
		},
		{
			name:  "OldRPC_MethodOnly",
			attrs: map[string]any{"rpc.system": "jsonrpc", "rpc.method": "Ping"},
			want:  "/Ping",
		},
		{
			name:  "OldRPC_ServiceOnly",
			attrs: map[string]any{"rpc.system": "grpc", "rpc.service": "billing.v1.Invoice"},
			want:  "billing.v1.Invoice",
		},
		{
			name:  "OldRPC_MethodStartsWithServiceText_NotQualified",
			attrs: map[string]any{"rpc.system": "grpc", "rpc.service": "cart", "rpc.method": "cartv2/Get"},
			want:  "cart/cartv2/Get",
		},
		{
			name:  "ServerAddress_IntegerPort_NoPortText",
			attrs: map[string]any{"server.address": "cache", "server.port": int64(6379)},
			want:  "cache:",
		},
		{
			name:  "NetPeerName_IntegerPort_NoPortText",
			attrs: map[string]any{"net.peer.name": "queue", "net.peer.port": int64(5672)},
			want:  "queue:",
		},
		{
			name:  "NetworkPeerAddress_IntegerPort_NoPortText",
			attrs: map[string]any{"network.peer.address": "10.3.0.7", "network.peer.port": int64(9042)},
			want:  "10.3.0.7:",
		},
		{
			name:  "EmptyServerAddress_NetPeerName",
			attrs: map[string]any{"server.address": "", "net.peer.name": "redis", "net.peer.port": "6380"},
			want:  "redis:6380",
		},
		{
			name:  "EmptyNetworkPeerAddress_NetPeerIP",
			attrs: map[string]any{"network.peer.address": "", "net.peer.ip": "10.2.0.9"},
			want:  "10.2.0.9",
		},
		{
			name:  "OnlyEmptyNetPeerName_Empty",
			attrs: map[string]any{"net.peer.name": ""},
			want:  "",
		},
		{
			name:  "EmptyServicePeerName_PeerService",
			attrs: map[string]any{"service.peer.name": "", "peer.service": "ledger"},
			want:  "ledger",
		},
		{
			name:  "CurrentRPCSystem_NoMethod_ServicePeerName",
			attrs: map[string]any{"rpc.system.name": "grpc", "service.peer.name": "orders"},
			want:  "orders",
		},
		{
			name:  "OldRPCSystem_NoMethod_PeerService",
			attrs: map[string]any{"rpc.system": "grpc", "peer.service": "billing"},
			want:  "billing",
		},
		{
			name:  "RPCSystem_NoMethod_HTTPHost",
			attrs: map[string]any{"rpc.system.name": "grpc", "http.host": "gateway.internal"},
			want:  "gateway.internal",
		},
		{
			name:  "RPCSystem_NoMethod_URLFull",
			attrs: map[string]any{"rpc.system.name": "connectrpc", "url.full": "https://search.example/q"},
			want:  "search.example",
		},
		{
			name:  "RPCSystem_NoMethod_NetPeerNameAndHTTPHost_NetPeerNameWins",
			attrs: map[string]any{"rpc.system": "grpc", "net.peer.name": "inventory", "http.host": "edge.internal"},
			want:  "inventory",
		},
		{
			name:  "HTTPHostAndServerAddress_HTTPHostWins",
			attrs: map[string]any{"http.host": "legacy.example", "server.address": "shop.example", "server.port": 443},
			want:  "legacy.example",
		},
		{
			name:  "HTTPHostAndNetPeerName_HTTPHostWins",
			attrs: map[string]any{"http.host": "api.example", "net.peer.name": "10-0-0-7.pod", "net.peer.port": "8080"},
			want:  "api.example",
		},
		{
			name:  "EmptyHTTPHost_ServerAddress",
			attrs: map[string]any{"http.host": "", "server.address": "auth.example"},
			want:  "auth.example",
		},
		{
			name:  "EmptyHTTPHost_NetPeerName",
			attrs: map[string]any{"http.host": "", "net.peer.name": "queue", "net.peer.port": "5672"},
			want:  "queue:5672",
		},
		{
			name:  "EmptyServerAddress_HTTPHost",
			attrs: map[string]any{"server.address": "", "http.host": "cdn.example"},
			want:  "cdn.example",
		},
		{
			name:  "OnlyEmptyHTTPHost_Empty",
			attrs: map[string]any{"http.host": ""},
			want:  "",
		},
		{
			name:  "CurrentRPCSystem_EmptyMethod_ServicePeerName",
			attrs: map[string]any{"rpc.system.name": "grpc", "rpc.method": "", "service.peer.name": "orders"},
			want:  "orders",
		},
		{
			name:  "CurrentRPCSystem_EmptyServerAddress_HTTPHost",
			attrs: map[string]any{"rpc.system.name": "grpc", "server.address": "", "http.host": "orders.example"},
			want:  "orders.example",
		},
		{
			name:  "OldRPCSystem_EmptyMethod_PeerService",
			attrs: map[string]any{"rpc.system": "grpc", "rpc.method": "", "peer.service": "billing"},
			want:  "billing",
		},
		{
			name:  "OldRPCSystem_EmptyNetPeerName_HTTPHost",
			attrs: map[string]any{"rpc.system": "grpc", "net.peer.name": "", "http.host": "ledger.example"},
			want:  "ledger.example",
		},
		{
			name:  "RPCSystem_EmptyServiceAndMethod_NetPeerName",
			attrs: map[string]any{"rpc.system": "grpc", "rpc.service": "", "rpc.method": "", "net.peer.name": "inventory", "net.peer.port": "9090"},
			want:  "inventory:9090",
		},
		{
			name:  "RPCSystem_ServiceAndEmptyMethod_ServiceWithSlash",
			attrs: map[string]any{"rpc.system": "grpc", "rpc.service": "checkout.v1.Cart", "rpc.method": "", "net.peer.name": "cart"},
			want:  "checkout.v1.Cart/",
		},
		{
			name:  "RPCSystem_OnlyEmptyMethod_Slash",
			attrs: map[string]any{"rpc.system.name": "grpc", "rpc.method": ""},
			want:  "/",
		},
		{
			name:  "RPCSystem_EmptyMethodAndEmptyPeerService_Slash",
			attrs: map[string]any{"rpc.system": "grpc", "rpc.method": "", "peer.service": ""},
			want:  "/",
		},
		{
			name:  "EmptyNetPeerName_URLFull",
			attrs: map[string]any{"net.peer.name": "", "net.peer.port": "8443", "url.full": "https://pay.example/charge"},
			want:  "pay.example",
		},
		{
			name:  "EmptyHTTPHost_PeerService",
			attrs: map[string]any{"http.host": "", "peer.service": "mailer"},
			want:  "mailer",
		},
		{
			name:  "EmptyURLFull_ServicePeerName",
			attrs: map[string]any{"url.full": "", "service.peer.name": "search"},
			want:  "search",
		},
		{
			name:  "URLWithNoHost_PeerService",
			attrs: map[string]any{"http.url": "/cart/items", "peer.service": "cart"},
			want:  "cart",
		},
		{
			name:  "URLThatDoesNotParse_PeerService",
			attrs: map[string]any{"url.full": "http://[::1", "peer.service": "geo"},
			want:  "geo",
		},
		{
			name:  "EmptyNetPeerNameWithPort_NoOtherValue_Port",
			attrs: map[string]any{"net.peer.name": "", "net.peer.port": "81", "peer.service": ""},
			want:  ":81",
		},
		{
			name:  "URLFullWithNoHost_HTTPURL",
			attrs: map[string]any{"url.full": "/checkout", "http.url": "https://orders.example/x"},
			want:  "orders.example",
		},
		{
			name:  "URLFullThatDoesNotParse_HTTPURL",
			attrs: map[string]any{"url.full": "http://[::1", "http.url": "https://stock.example/x"},
			want:  "stock.example",
		},
		{
			name:  "HTTPURLWithNoHost_URLFull",
			attrs: map[string]any{"url.full": "https://tax.example/rate", "http.url": "/rate"},
			want:  "tax.example",
		},
		{
			name:  "BothURLsWithNoHost_PeerService",
			attrs: map[string]any{"url.full": "/a", "http.url": "/b", "peer.service": "fraud"},
			want:  "fraud",
		},
		{
			name:  "URLFullWithNoHostAndHTTPURLThatDoesNotParse_Empty",
			attrs: map[string]any{"url.full": "/a", "http.url": "http://[::1"},
			want:  "",
		},
		{
			name:  "UpperCaseSchemeURLFull_ItsHost",
			attrs: map[string]any{"url.full": "HTTPS://orders.example/x", "http.url": "https://legacy.example/x"},
			want:  "orders.example",
		},
		{
			name:  "UpperCaseSchemeHTTPURL_ItsHost",
			attrs: map[string]any{"http.url": "HTTPS://billing.example/x"},
			want:  "billing.example",
		},
		{
			name:  "WebSocketSchemeURL_ItsHost",
			attrs: map[string]any{"url.full": "wss://stream.example/feed"},
			want:  "stream.example",
		},
		{
			name:  "GRPCSchemeURLWithPort_ItsHostAndPort",
			attrs: map[string]any{"http.url": "grpc://ledger.example:50051"},
			want:  "ledger.example:50051",
		},
		{
			name:  "NoSchemeURLWithSchemeSeparatorInQuery_ItsHost",
			attrs: map[string]any{"url.full": "auth.example/login?next=https://shop.example/"},
			want:  "auth.example",
		},
		{
			name:  "URLFullWithPortAndNoHostName_HTTPURL",
			attrs: map[string]any{"url.full": "https://:443/x", "http.url": "https://pay.example/x"},
			want:  "pay.example",
		},
		{
			name:  "OnlyURLWithPortAndNoHostName_Port",
			attrs: map[string]any{"url.full": "https://:443/x"},
			want:  ":443",
		},
		{
			name:  "IPv6ServerAddressAndPort_NoBrackets",
			attrs: map[string]any{"server.address": "2001:db8::1", "server.port": "443"},
			want:  "2001:db8::1:443",
		},
		{
			name:  "IPv6ServerAddressWithNoPort_AsItIs",
			attrs: map[string]any{"server.address": "2001:db8::1:443"},
			want:  "2001:db8::1:443",
		},
		{
			name:  "BracketedIPv6AndPort_AsItIs",
			attrs: map[string]any{"net.peer.name": "[2001:db8::2]", "net.peer.port": "8080"},
			want:  "[2001:db8::2]:8080",
		},
		{
			name:  "IPv6WithZoneAndIntegerPort_NoBracketsAndNoPortText",
			attrs: map[string]any{"network.peer.address": "fe80::1%eth0", "network.peer.port": 9000},
			want:  "fe80::1%eth0:",
		},
		{
			name:  "AddressWithOneColonAndPort_NoBrackets",
			attrs: map[string]any{"server.address": "proxy.example:3128", "server.port": "80"},
			want:  "proxy.example:3128:80",
		},
		{
			name:  "IPv4AndPort_NoBrackets",
			attrs: map[string]any{"net.sock.peer.addr": "10.0.0.2", "net.sock.peer.port": "81"},
			want:  "10.0.0.2:81",
		},
		{
			name:  "OnlyEmptyPeerService_Empty",
			attrs: map[string]any{"peer.service": ""},
			want:  "",
		},
		{
			name:  "OnlyURLWithNoHost_Empty",
			attrs: map[string]any{"url.full": "/health"},
			want:  "",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			span := ptrace.NewSpan()
			require.NoError(t, span.Attributes().FromRaw(testCase.attrs))

			got, ok := getRemoteAddress(span)
			assert.True(t, ok)
			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestGetRemoteAddressNotFound(t *testing.T) {
	testCases := []struct {
		name  string
		attrs map[string]any
	}{
		{name: "NoAddressName", attrs: map[string]any{"http.request.method": "GET"}},
		{name: "RPCSystemOnly", attrs: map[string]any{"rpc.system.name": "grpc"}},
		{name: "RPCSystemAndEmptyService", attrs: map[string]any{"rpc.system": "grpc", "rpc.service": ""}},
		{name: "OnlyURLThatDoesNotParse", attrs: map[string]any{"url.full": "http://[::1"}},
		{name: "BothURLsDoNotParse", attrs: map[string]any{"url.full": "http://[::1", "http.url": "http://[::2"}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			span := ptrace.NewSpan()
			require.NoError(t, span.Attributes().FromRaw(testCase.attrs))

			_, ok := getRemoteAddress(span)
			assert.False(t, ok)
		})
	}
}

func TestBuildMetricKeyTellsApartSpansWithAndWithoutTheResourceAttribute(t *testing.T) {
	testCases := []struct {
		name         string
		dimension    string
		firstSpan    map[string]any
		firstRes     map[string]any
		secondSpan   map[string]any
		secondRes    map[string]any
		wantSameKey  bool
		wantFirstKV  map[string]any
		wantSecondKV map[string]any
	}{
		{
			name:         "SameName_ResourceAndSpan",
			dimension:    "deployment.environment",
			firstRes:     map[string]any{"deployment.environment": "production"},
			secondSpan:   map[string]any{"deployment.environment": "production"},
			wantFirstKV:  map[string]any{"deployment.environment": "production", "resource_deployment.environment": "production"},
			wantSecondKV: map[string]any{"deployment.environment": "production"},
		},
		{
			name:         "OldNameOnResourceAndCurrentNameOnSpan",
			dimension:    "deployment.environment",
			firstRes:     map[string]any{"deployment.environment": "staging"},
			secondSpan:   map[string]any{"deployment.environment.name": "staging"},
			wantFirstKV:  map[string]any{"deployment.environment": "staging", "resource_deployment.environment": "staging"},
			wantSecondKV: map[string]any{"deployment.environment": "staging"},
		},
		{
			name:         "SpanValueDoesNotReplaceTheResourceValue",
			dimension:    "deployment.environment",
			firstSpan:    map[string]any{"deployment.environment.name": "dev"},
			firstRes:     map[string]any{"deployment.environment": "production"},
			secondSpan:   map[string]any{"deployment.environment.name": "dev"},
			secondRes:    map[string]any{"deployment.environment": "qa"},
			wantFirstKV:  map[string]any{"deployment.environment": "dev", "resource_deployment.environment": "production"},
			wantSecondKV: map[string]any{"deployment.environment": "dev", "resource_deployment.environment": "qa"},
		},
		{
			name:         "OldNameAndCurrentNameOnResource_SameKey",
			dimension:    "deployment.environment",
			firstRes:     map[string]any{"deployment.environment": "canary"},
			secondRes:    map[string]any{"deployment.environment.name": "canary"},
			wantSameKey:  true,
			wantFirstKV:  map[string]any{"deployment.environment": "canary", "resource_deployment.environment": "canary"},
			wantSecondKV: map[string]any{"deployment.environment": "canary", "resource_deployment.environment": "canary"},
		},
		{
			name:         "OnSpanOnly_SameKey",
			dimension:    "deployment.environment",
			firstSpan:    map[string]any{"deployment.environment": "qa"},
			secondSpan:   map[string]any{"deployment.environment.name": "qa"},
			wantSameKey:  true,
			wantFirstKV:  map[string]any{"deployment.environment": "qa"},
			wantSecondKV: map[string]any{"deployment.environment": "qa"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			p := newProcessorImp(&mocks.MetricsExporter{}, &mocks.TracesConsumer{}, nil, cumulative, zaptest.NewLogger(t), []ExcludePattern{})
			dims := newDimensions([]Dimension{{Name: testCase.dimension}})
			environmentLabels := func(span map[string]any, resource map[string]any) (metricKey, map[string]any) {
				s := ptrace.NewSpan()
				require.NoError(t, s.Attributes().FromRaw(span))
				resourceAttr := pcommon.NewMap()
				require.NoError(t, resourceAttr.FromRaw(resource))
				labels := map[string]any{}
				for name, value := range p.buildDimensionKVs("checkout", s, dims, resourceAttr).AsRaw() {
					if strings.Contains(name, "environment") {
						labels[name] = value
					}
				}
				return p.buildMetricKey("checkout", s, dims, resourceAttr), labels
			}

			firstKey, firstLabels := environmentLabels(testCase.firstSpan, testCase.firstRes)
			secondKey, secondLabels := environmentLabels(testCase.secondSpan, testCase.secondRes)

			assert.Equal(t, testCase.wantSameKey, firstKey == secondKey)
			assert.Equal(t, testCase.wantFirstKV, firstLabels)
			assert.Equal(t, testCase.wantSecondKV, secondLabels)
		})
	}
}

func TestGetDimensionValueWithResourceEqualsTheFamilyValue(t *testing.T) {
	members := []string{"db.namespace", "db.elasticsearch.cluster.name", "db.name"}
	dim := dimension{name: members[0], members: members}
	inputs := 0
	var fill func(position int, spanAttr pcommon.Map, resourceAttr pcommon.Map)
	fill = func(position int, spanAttr pcommon.Map, resourceAttr pcommon.Map) {
		if position == 2*len(members) {
			inputs++
			wantValue, wantOK := semconvfamilies.Value(members, spanAttr, resourceAttr)
			wantResourceValue, wantInResource := semconvfamilies.Value(members, resourceAttr)

			value, ok, resourceValue, foundInResource := getDimensionValueWithResource(dim, spanAttr, resourceAttr)

			assert.Equal(t, wantOK, ok, "span %v resource %v", spanAttr.AsRaw(), resourceAttr.AsRaw())
			assert.Equal(t, wantInResource, foundInResource, "span %v resource %v", spanAttr.AsRaw(), resourceAttr.AsRaw())
			if ok && wantOK {
				assert.Equal(t, wantValue.Str(), value.Str(), "span %v resource %v", spanAttr.AsRaw(), resourceAttr.AsRaw())
			}
			if foundInResource && wantInResource {
				assert.Equal(t, wantResourceValue.Str(), resourceValue.Str(), "span %v resource %v", spanAttr.AsRaw(), resourceAttr.AsRaw())
			}
			return
		}
		name := members[position/2]
		target := spanAttr
		if position%2 == 1 {
			target = resourceAttr
		}
		for _, state := range []string{"absent", "empty", "value"} {
			target.Remove(name)
			switch state {
			case "empty":
				target.PutStr(name, "")
			case "value":
				target.PutStr(name, fmt.Sprintf("value-%d", position))
			}
			fill(position+1, spanAttr, resourceAttr)
		}
		target.Remove(name)
	}
	fill(0, pcommon.NewMap(), pcommon.NewMap())
	assert.Equal(t, 729, inputs)
}

func TestMetricKeysAreEqualOnlyForEqualLabels(t *testing.T) {
	p := newProcessorImp(&mocks.MetricsExporter{}, &mocks.TracesConsumer{}, nil, cumulative, zaptest.NewLogger(t), []ExcludePattern{})
	dims := newDimensions([]Dimension{{Name: "deployment.environment"}, {Name: "k8s.namespace.name"}})
	names := []string{"deployment.environment.name", "deployment.environment", "k8s.namespace.name"}

	testCases := []struct {
		name   string
		key    func(span ptrace.Span, resourceAttr pcommon.Map) metricKey
		labels func(span ptrace.Span, resourceAttr pcommon.Map) pcommon.Map
	}{
		{
			name: "LatencyAndCalls",
			key: func(span ptrace.Span, resourceAttr pcommon.Map) metricKey {
				return p.buildMetricKey("checkout", span, dims, resourceAttr)
			},
			labels: func(span ptrace.Span, resourceAttr pcommon.Map) pcommon.Map {
				return p.buildDimensionKVs("checkout", span, dims, resourceAttr)
			},
		},
		{
			name: "DatabaseAndExternalCalls",
			key: func(span ptrace.Span, resourceAttr pcommon.Map) metricKey {
				return p.buildCustomMetricKey("checkout", span, dims, resourceAttr, nil)
			},
			labels: func(span ptrace.Span, resourceAttr pcommon.Map) pcommon.Map {
				return p.buildCustomDimensionKVs("checkout", span, dims, resourceAttr, nil)
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			labelsOfKey := map[metricKey]string{}
			keyOfLabels := map[string]metricKey{}
			span := ptrace.NewSpan()
			span.SetName("pay")
			resourceAttr := pcommon.NewMap()
			var fill func(position int)
			fill = func(position int) {
				if position == 2*len(names) {
					key := testCase.key(span, resourceAttr)
					labels := fmt.Sprint(testCase.labels(span, resourceAttr).AsRaw())
					if seen, ok := labelsOfKey[key]; ok {
						assert.Equal(t, seen, labels, "one key for two label sets: span %v resource %v", span.Attributes().AsRaw(), resourceAttr.AsRaw())
					}
					if seen, ok := keyOfLabels[labels]; ok {
						assert.Equal(t, seen, key, "two keys for one label set: span %v resource %v", span.Attributes().AsRaw(), resourceAttr.AsRaw())
					}
					labelsOfKey[key], keyOfLabels[labels] = labels, key
					return
				}
				name := names[position/2]
				target := span.Attributes()
				if position%2 == 1 {
					target = resourceAttr
				}
				// Each name is absent, empty, or has one of two values that
				// the other names can have too.
				for _, value := range []string{"absent", "", "prod", "dev"} {
					target.Remove(name)
					if value != "absent" {
						target.PutStr(name, value)
					}
					fill(position + 1)
				}
				target.Remove(name)
			}
			fill(0)
			assert.Len(t, labelsOfKey, len(keyOfLabels))
		})
	}
}
