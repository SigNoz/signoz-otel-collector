package fingerprint

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

// The logs and traces exporters store FingerprintHash(attrs.AsRaw()) in the
// fingerprint of a resource. MapHasher must give the same value for each
// type of value.
func TestMapHasherEqualsFingerprintHash(t *testing.T) {
	var h MapHasher
	for name, attrs := range map[string]map[string]any{
		"empty":   {},
		"strings": {"service.name": "checkout", "k8s.pod.name": "checkout-7f9c", "deployment.environment": ""},
		"sorted":  {"b": "1", "a": "2", "B": "3", "a.b": "4", "ab": "5", "é": "6"},
		"numbers": {"process.pid": int64(4242), "zero": int64(0), "negative": int64(-7), "ratio": 0.1, "whole": 3.0, "large": 1234567.0, "small": 0.00001234, "huge": 1e21},
		"bools":   {"enabled": true, "disabled": false},
		"nested":  {"deployment": map[string]any{"tier": "canary", "replicas": int64(3), "zones": []any{"a", "b"}}, "args": []any{"--port", int64(8080), 1.5, true}},
		"other":   {"raw": []byte{1, 2, 255}, "none": nil, "long": strings.Repeat("x", 1000)},
	} {
		t.Run(name, func(t *testing.T) {
			m := pcommon.NewMap()
			require.NoError(t, m.FromRaw(attrs))
			assert.Equal(t, FingerprintHash(m.AsRaw()), h.Hash(m, nil))
		})
	}
}

// A map from the wire can have a name two times. AsRaw keeps the last value.
func TestMapHasherWithANameTwoTimes(t *testing.T) {
	ld, err := (&plog.JSONUnmarshaler{}).UnmarshalLogs([]byte(`{"resourceLogs":[{"resource":{"attributes":[
		{"key":"service.name","value":{"stringValue":"cart"}},
		{"key":"k8s.pod.name","value":{"stringValue":"checkout-7f9c"}},
		{"key":"service.name","value":{"stringValue":"checkout"}}]}}]}`))
	require.NoError(t, err)
	m := ld.ResourceLogs().At(0).Resource().Attributes()
	require.Equal(t, 3, m.Len())

	var h MapHasher
	assert.Equal(t, FingerprintHash(m.AsRaw()), h.Hash(m, nil))
	assert.Equal(t, FingerprintHash(map[string]any{"service.name": "checkout", "k8s.pod.name": "checkout-7f9c"}), h.Hash(m, nil))
}

func TestMapHasherLeavesOutTheSkippedNames(t *testing.T) {
	m := pcommon.NewMap()
	require.NoError(t, m.FromRaw(map[string]any{"service.name": "checkout", "k8s.pod.name": "checkout-7f9c", "process.pid": int64(7)}))
	var h MapHasher
	skip := map[string]struct{}{"k8s.pod.name": {}, "not.in.the.map": {}}
	assert.Equal(t, FingerprintHash(map[string]any{"service.name": "checkout", "process.pid": int64(7)}), h.Hash(m, skip))
}
