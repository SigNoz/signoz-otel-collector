package metering

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
