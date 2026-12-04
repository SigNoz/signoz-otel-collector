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
			name: "ReplicatedMergeTree_DefaultPath",
			op: MergeTree{
				Replicated: true,
				OrderBy:    "(window_id, ts)",
			},
			wantSQL: "ReplicatedMergeTree ORDER BY (window_id, ts)",
		},
		{
			name: "ReplicatedMergeTree_ReplicaPath",
			op: MergeTree{
				Replicated:  true,
				ReplicaPath: "/clickhouse/tables/{uuid}/all",
				ReplicaName: "{shard}-{replica}",
				OrderBy:     "(window_id, ts)",
			},
			wantSQL: "ReplicatedMergeTree('/clickhouse/tables/{uuid}/all', '{shard}-{replica}') ORDER BY (window_id, ts)",
		},
		{
			name: "ReplacingMergeTree_ReplicaPath_NotReplicated",
			op: ReplacingMergeTree{
				MergeTree: MergeTree{
					ReplicaPath: "/clickhouse/tables/{uuid}/all",
					ReplicaName: "{shard}-{replica}",
					OrderBy:     "from_id",
				},
				Version: "window_id",
			},
			wantSQL: "ReplacingMergeTree(window_id) ORDER BY from_id",
		},
		{
			name: "ReplicatedReplacingMergeTree_ReplicaPath_Version",
			op: ReplacingMergeTree{
				MergeTree: MergeTree{
					Replicated:  true,
					ReplicaPath: "/clickhouse/tables/{uuid}/all",
					ReplicaName: "{shard}-{replica}",
					OrderBy:     "from_id",
				},
				Version: "window_id",
			},
			wantSQL: "ReplicatedReplacingMergeTree('/clickhouse/tables/{uuid}/all', '{shard}-{replica}', window_id) ORDER BY from_id",
		},
	}

	for _, tc := range testCases {
		gotSQL := tc.op.ToSQL()
		if gotSQL != tc.wantSQL {
			t.Errorf("got %s, want %s", gotSQL, tc.wantSQL)
		}
	}
}
