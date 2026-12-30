package migrate

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCreateDatabaseQuery(t *testing.T) {
	testCases := []struct {
		name     string
		database string
		cluster  string
		expected string
	}{
		{
			name:     "ClusterSet_IncludesOnCluster",
			database: "signoz_traces",
			cluster:  "cluster",
			expected: "CREATE DATABASE signoz_traces ON CLUSTER cluster",
		},
		{
			name:     "ClusterEmpty_OmitsOnCluster",
			database: "signoz_logs",
			cluster:  "",
			expected: "CREATE DATABASE signoz_logs",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.expected, createDatabaseQuery(testCase.database, testCase.cluster))
		})
	}
}
