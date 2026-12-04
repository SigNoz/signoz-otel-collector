package metering

import "fmt"

// Dimension is a resource attribute meters are split by. The meter connector
// and the metrics exporter both take a list of these, so one config value can
// set both.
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
