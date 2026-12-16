package schemamigrator

import (
	"testing"
)

func TestTableEngine(t *testing.T) {
	testCases := []struct {
		name    string
		op      TableEngine
		wantSQL string
	}{
		{
			name: "create table",
			op: ReplacingMergeTree{
				MergeTree: MergeTree{
					OrderBy: "(timestamp, resource_id)",
				},
			},
			wantSQL: "ReplacingMergeTree ORDER BY (timestamp, resource_id)",
		},
		{
			name: "create table with distributed engine",
			op: Distributed{
				Database:    "default",
				Table:       "logs",
				Cluster:     "cluster",
				ShardingKey: "rand()",
			},
			wantSQL: "Distributed('cluster', default, logs, rand())",
		},
		{
			name: "MergeTree_Replicated_CustomParams",
			op: MergeTree{
				ReplicatedParams: "'/tables/{uuid}/all', '{shard}-{replica}'",
				OrderBy:          "ts",
			}.WithReplication(),
			wantSQL: "ReplicatedMergeTree('/tables/{uuid}/all', '{shard}-{replica}') ORDER BY ts",
		},
		{
			name: "ReplacingMergeTree_Replicated_CustomParamsAndVersion",
			op: ReplacingMergeTree{
				MergeTree: MergeTree{ReplicatedParams: "'/all', '{replica}'", OrderBy: "from_id"},
				Version:   "window_id",
			}.WithReplication(),
			wantSQL: "ReplicatedReplacingMergeTree('/all', '{replica}', window_id) ORDER BY from_id",
		},
		{
			name: "ReplacingMergeTree_NotReplicated_IgnoresCustomParams",
			op: ReplacingMergeTree{
				MergeTree: MergeTree{ReplicatedParams: "'/x', '{replica}'", OrderBy: "id"},
			},
			wantSQL: "ReplacingMergeTree ORDER BY id",
		},
	}

	for _, tc := range testCases {
		gotSQL := tc.op.ToSQL()
		if gotSQL != tc.wantSQL {
			t.Errorf("got %s, want %s", gotSQL, tc.wantSQL)
		}
	}
}
