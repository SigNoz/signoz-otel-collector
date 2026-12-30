package clickhousetracesexporter

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestScopeTagsHaveTheNameAndTheVersionOfTheScope(t *testing.T) {
	testCases := []struct {
		name  string
		scope InstrumentationScope
		want  map[string]string
	}{
		{
			name: "AttributeWithTheNameOfAScopeField",
			scope: InstrumentationScope{Name: "otel-go", Version: "1.2.0", Attributes: map[string]string{
				"scope.name": "custom", "scope.version": "9", "lang": "go",
			}},
			want: map[string]string{"scope.name": "otel-go", "scope.version": "1.2.0", "lang": "go"},
		},
		{
			name:  "ScopeWithNoName",
			scope: InstrumentationScope{Attributes: map[string]string{"scope.name": "custom", "lang": "go"}},
			want:  map[string]string{"lang": "go"},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			got := make(map[string]string)
			for _, tag := range testCase.scope.GetSpanAttributes() {
				assert.Equal(t, "scope", tag.TagType)
				got[tag.Key] = tag.StringValue
			}
			assert.Equal(t, testCase.want, got)
		})
	}
}
