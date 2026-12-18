package metering

import (
	"fmt"

	"go.opentelemetry.io/collector/pdata/pcommon"

	"github.com/SigNoz/signoz-otel-collector/internal/common/semconvfamilies"
)

// Dimension is a resource attribute meters are split by.
type Dimension struct {
	Name string `mapstructure:"name"`

	// prevent unkeyed literal initialization
	_ struct{}
}

// DefaultDimensions are used when the config sets none.
func DefaultDimensions() []Dimension {
	return []Dimension{
		{Name: "service.name"},
		{Name: "deployment.environment"},
		{Name: "host.name"},
	}
}

// ValidateDimensions checks duplicates for dimensions.
func ValidateDimensions(dimensions []Dimension) error {
	names := make(map[string]struct{}, len(dimensions))
	for _, dimension := range dimensions {
		if _, ok := names[dimension.Name]; ok {
			return fmt.Errorf("duplicate dimension name %s", dimension.Name)
		}
		names[dimension.Name] = struct{}{}
	}
	return nil
}

// DimensionFamilies returns the semantic-convention family of each dimension.
func DimensionFamilies(dimensions []Dimension) [][]string {
	families := make([][]string, 0, len(dimensions))
	for _, dimension := range dimensions {
		families = append(families, semconvfamilies.Members(dimension.Name))
	}
	return families
}

// PutDimensions puts into labels each dimension family the resource has.
func PutDimensions(labels pcommon.Map, families [][]string, resource pcommon.Map) {
	// A dimension that has an old and a current name gives a label for each
	// name, with the same value, so a reader of either name finds it.
	for _, names := range families {
		value, ok := semconvfamilies.Value(names, resource)
		if !ok {
			continue
		}
		for _, name := range names {
			labels.PutStr(name, value.AsString())
		}
	}
}
