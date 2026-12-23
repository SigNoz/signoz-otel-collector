package metering

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

func TestValidateDimensions(t *testing.T) {
	testCases := []struct {
		name       string
		dimensions []Dimension
		err        string
	}{
		{name: "Defaults_Valid", dimensions: DefaultDimensions()},
		{name: "Empty_Valid"},
		{name: "Duplicate_Error", dimensions: []Dimension{{Name: "host.name"}, {Name: "host.name"}}, err: "duplicate dimension name host.name"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateDimensions(testCase.dimensions)
			if testCase.err != "" {
				assert.EqualError(t, err, testCase.err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestPutDimensions(t *testing.T) {
	testCases := []struct {
		name       string
		dimensions []Dimension
		resource   map[string]any
		want       map[string]any
	}{
		{
			name:       "OldName_BothLabels",
			dimensions: []Dimension{{Name: "deployment.environment"}},
			resource:   map[string]any{"deployment.environment": "staging"},
			want:       map[string]any{"deployment.environment": "staging", "deployment.environment.name": "staging"},
		},
		{
			name:       "CurrentName_BothLabels",
			dimensions: []Dimension{{Name: "deployment.environment"}},
			resource:   map[string]any{"deployment.environment.name": "production"},
			want:       map[string]any{"deployment.environment": "production", "deployment.environment.name": "production"},
		},
		{
			name:       "BothNames_CurrentValue",
			dimensions: []Dimension{{Name: "deployment.environment"}},
			resource:   map[string]any{"deployment.environment": "qa", "deployment.environment.name": "canary"},
			want:       map[string]any{"deployment.environment": "canary", "deployment.environment.name": "canary"},
		},
		{
			name:       "NoFamily_OwnNameOnly",
			dimensions: []Dimension{{Name: "service.name"}, {Name: "host.name"}},
			resource:   map[string]any{"service.name": "cart", "pod": "p1"},
			want:       map[string]any{"service.name": "cart"},
		},
		{
			name:       "EmptyValue_Kept",
			dimensions: []Dimension{{Name: "host.name"}},
			resource:   map[string]any{"host.name": ""},
			want:       map[string]any{"host.name": ""},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			resource := pcommon.NewMap()
			require.NoError(t, resource.FromRaw(testCase.resource))
			labels := pcommon.NewMap()

			PutDimensions(labels, DimensionFamilies(testCase.dimensions), resource)

			assert.Equal(t, testCase.want, labels.AsRaw())
		})
	}
}
