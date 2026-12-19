package logspattern

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

func TestMessage(t *testing.T) {
	testCases := []struct {
		name string
		body func() pcommon.Value
		want string
	}{
		{name: "StringBody_Itself", body: func() pcommon.Value { return pcommon.NewValueStr("disk sda full") }, want: "disk sda full"},
		{name: "BytesBody_AsText", body: func() pcommon.Value {
			v := pcommon.NewValueBytes()
			v.Bytes().FromRaw([]byte("cache warmup done"))
			return v
		}, want: "cache warmup done"},
		{name: "MapBody_MessageKey", body: func() pcommon.Value {
			v := pcommon.NewValueMap()
			v.Map().PutStr("message", "user 42 logged in")
			v.Map().PutStr("level", "info")
			return v
		}, want: "user 42 logged in"},
		{name: "MapBody_NoMessageKey_Empty", body: func() pcommon.Value {
			v := pcommon.NewValueMap()
			v.Map().PutStr("status", "ok")
			return v
		}, want: ""},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, Message(testCase.body()))
		})
	}
}
