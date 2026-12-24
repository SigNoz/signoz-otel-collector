package schemamigrator

import (
	"fmt"
	"time"
)

var MetadataMigrations = []SchemaMigrationRecord{
	{
		MigrationID: 1000,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "attributes_metadata",
				Columns: []Column{
					{Name: "unix_milli", Type: ColumnTypeUInt64},
					{Name: "data_source", Type: ColumnTypeString},
					{Name: "resource_fingerprint", Type: ColumnTypeUInt64},
					{Name: "attrs_fingerprint", Type: ColumnTypeUInt64},
					{Name: "resource_attributes", Type: MapColumnType{KeyType: LowCardinalityColumnType{ColumnTypeString}, ValueType: ColumnTypeString}},
					{Name: "attributes", Type: MapColumnType{KeyType: LowCardinalityColumnType{ColumnTypeString}, ValueType: ColumnTypeString}},
				},
				Indexes: []Index{
					{Name: "idx_resource_attributes_map_keys", Expression: "mapKeys(resource_attributes)", Type: "tokenbf_v1(1024, 2, 0)", Granularity: 1},
					{Name: "idx_attributes_map_keys", Expression: "mapKeys(attributes)", Type: "tokenbf_v1(1024, 2, 0)", Granularity: 1},
					{Name: "idx_resource_attributes_map_values", Expression: "mapValues(resource_attributes)", Type: "ngrambf_v1(4, 5000, 2, 0)", Granularity: 1},
					{Name: "idx_attributes_map_values", Expression: "mapValues(attributes)", Type: "ngrambf_v1(4, 5000, 2, 0)", Granularity: 1},
				},
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toDate(unix_milli / 1000)",
						OrderBy:     "(data_source, unix_milli, resource_fingerprint, attrs_fingerprint)",
						TTL:         "toDateTime(unix_milli / 1000) + INTERVAL 2592000 SECOND DELETE",
						Settings: TableSettings{
							{Name: "ttl_only_drop_parts", Value: "1"},
							{Name: "index_granularity", Value: "8192"},
						},
					},
				},
			},
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_attributes_metadata",
				Columns: []Column{
					{Name: "unix_milli", Type: ColumnTypeUInt64},
					{Name: "data_source", Type: ColumnTypeString},
					{Name: "resource_fingerprint", Type: ColumnTypeUInt64},
					{Name: "attrs_fingerprint", Type: ColumnTypeUInt64},
					{Name: "resource_attributes", Type: MapColumnType{KeyType: LowCardinalityColumnType{ColumnTypeString}, ValueType: ColumnTypeString}},
					{Name: "attributes", Type: MapColumnType{KeyType: LowCardinalityColumnType{ColumnTypeString}, ValueType: ColumnTypeString}},
				},
				Engine: Distributed{
					Database:    "signoz_metadata",
					Table:       "attributes_metadata",
					ShardingKey: "cityHash64(data_source, resource_fingerprint, attrs_fingerprint)",
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_attributes_metadata",
			},
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "attributes_metadata",
			},
		},
	},
	{
		MigrationID: 1001,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "column_evolution_metadata",
				Columns: []Column{
					{Name: "signal", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "column_name", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "column_type", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "field_context", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "field_name", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "version", Type: ColumnTypeUInt32, Codec: "DoubleDelta, ZSTD(1)"},
					{Name: "release_time", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
				},
				Engine: AggregatingMergeTree{
					MergeTree: MergeTree{
						OrderBy:     "(signal, column_name, column_type, field_context, field_name, version)",
						PartitionBy: "toDate(release_time / 1000000000)",
					},
				},
			},
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_column_evolution_metadata",
				Columns: []Column{
					{Name: "signal", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "column_name", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "column_type", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "field_context", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "field_name", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "version", Type: ColumnTypeUInt32, Codec: "DoubleDelta, ZSTD(1)"},
					{Name: "release_time", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
				},
				Engine: Distributed{
					Database:    "signoz_metadata",
					Table:       "column_evolution_metadata",
					ShardingKey: "cityHash64(signal,column_name)",
				},
			},
			InsertIntoTable{
				Database:    "signoz_metadata",
				Table:       "distributed_column_evolution_metadata",
				LightWeight: true,
				Synchronous: true,
				Columns:     []string{"signal", "column_name", "column_type", "field_context", "field_name", "version", "release_time"},
				Values:      "('logs', 'resources_string', 'Map(LowCardinality(String), Float64)', 'resource', '__all__', 0, 0)",
			},
			InsertIntoTable{
				Database:    "signoz_metadata",
				Table:       "distributed_column_evolution_metadata",
				LightWeight: true,
				Synchronous: true,
				Columns:     []string{"signal", "column_name", "column_type", "field_context", "field_name", "version", "release_time"},
				Values:      fmt.Sprintf("('logs', 'resource', 'JSON()', 'resource', '__all__', 1, %d)", time.Now().UnixNano()),
			},
			InsertIntoTable{
				Database:    "signoz_metadata",
				Table:       "distributed_column_evolution_metadata",
				LightWeight: true,
				Synchronous: true,
				Columns:     []string{"signal", "column_name", "column_type", "field_context", "field_name", "version", "release_time"},
				Values:      "('traces', 'resources_string', 'Map(LowCardinality(String), Float64)', 'resource', '__all__', 0, 0)",
			},
			InsertIntoTable{
				Database:    "signoz_metadata",
				Table:       "distributed_column_evolution_metadata",
				LightWeight: true,
				Synchronous: true,
				Columns:     []string{"signal", "column_name", "column_type", "field_context", "field_name", "version", "release_time"},
				Values:      fmt.Sprintf("('traces', 'resource', 'JSON()', 'resource', '__all__', 1, %d)", time.Now().UnixNano()),
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_column_evolution_metadata",
			},
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "column_evolution_metadata",
			},
		},
	},
	{
		MigrationID: 1002,
		UpItems: []Operation{
			InsertIntoTable{
				Database:    "signoz_metadata",
				Table:       "distributed_column_evolution_metadata",
				LightWeight: true,
				Synchronous: true,
				Columns:     []string{"signal", "column_name", "column_type", "field_context", "field_name", "version", "release_time"},
				Values:      fmt.Sprintf("('traces', 'attributes', 'JSON()', 'attribute', '__all__', 1, %d)", time.Now().UnixNano()),
			},
		},
		DownItems: []Operation{},
	},
	{
		MigrationID: 1003,
		UpItems: []Operation{
			// No partition: a key is written again each day, and
			// ReplacingMergeTree makes one row for each key only inside a
			// partition.
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "field_keys_v2",
				Columns:  fieldKeysColumns,
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						OrderBy: "(signal, source, metric_name, field_context, field_name, field_data_type)",
						TTL:     "last_seen + toIntervalDay(90)",
					},
					Version: "last_seen",
				},
			},
			// The sharding key puts all rows of a key on one shard.
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_field_keys_v2",
				Columns:  fieldKeysColumns,
				Engine: Distributed{
					Database:    "signoz_metadata",
					Table:       "field_keys_v2",
					ShardingKey: "cityHash64(signal, source, metric_name, field_name)",
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_field_keys_v2",
			},
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "field_keys_v2",
			},
		},
	},
	{
		MigrationID: 1004,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "field_values_sets",
				Columns:  fieldValuesSetsColumns,
				Projections: []Projection{
					{
						Name: "p_field_values",
						Query: `SELECT signal, source, field_name, metric_name, field_context, field_data_type, string_value, number_value, toDate(last_seen, 'UTC'), min(first_seen), max(last_seen), count()
GROUP BY signal, source, field_name, metric_name, field_context, field_data_type, string_value, number_value, toDate(last_seen, 'UTC')`,
					},
				},
				Engine: AggregatingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toMonday(last_seen, 'UTC')",
						OrderBy:     "(signal, source, field_name, metric_name, field_context, field_data_type, string_value, number_value, resource_hash, attrs_hash)",
						TTL:         "last_seen + toIntervalDay(30)",
						Settings: TableSettings{
							{Name: "ttl_only_drop_parts", Value: "1"},
							// An AggregatingMergeTree table refuses a projection with the default mode.
							{Name: "deduplicate_merge_projection_mode", Value: "'rebuild'"},
						},
					},
				},
			},
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_field_values_sets",
				Columns:  fieldValuesSetsColumns,
				Engine: Distributed{
					Database:    "signoz_metadata",
					Table:       "field_values_sets",
					ShardingKey: "cityHash64(resource_hash)",
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_field_values_sets",
			},
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "field_values_sets",
			},
		},
	},
	{
		MigrationID: 1005,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "field_days_over_limit",
				Columns:  fieldDaysOverLimitColumns,
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toMonday(day)",
						OrderBy:     "(signal, source, field_name, metric_name, field_context, field_data_type, day)",
						TTL:         "day + toIntervalDay(30)",
						Settings: TableSettings{
							{Name: "ttl_only_drop_parts", Value: "1"},
						},
					},
				},
			},
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_field_days_over_limit",
				Columns:  fieldDaysOverLimitColumns,
				Engine: Distributed{
					Database:    "signoz_metadata",
					Table:       "field_days_over_limit",
					ShardingKey: "cityHash64(signal, source, metric_name, field_name)",
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_field_days_over_limit",
			},
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "field_days_over_limit",
			},
		},
	},
	{
		MigrationID: 1006,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "changes",
				Columns:  changesColumns,
				Engine: AggregatingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toDate(last_reported_unix_milli / 1000)",
						OrderBy:     "(kind, signal, labels, source, event_name, event_id)",
						TTL:         "toDateTime(last_reported_unix_milli / 1000) + toIntervalDay(90)",
						Settings: TableSettings{
							{Name: "ttl_only_drop_parts", Value: "1"},
						},
					},
				},
			},
			CreateTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_changes",
				Columns:  changesColumns,
				Engine: Distributed{
					Database:    "signoz_metadata",
					Table:       "changes",
					ShardingKey: "cityHash64(kind, signal, labels)",
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "distributed_changes",
			},
			DropTableOperation{
				Database: "signoz_metadata",
				Table:    "changes",
			},
		},
	},
}

var fieldKeysColumns = []Column{
	{Name: "signal", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "source", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_context", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_name", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_data_type", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "last_seen", Type: DateTimeColumnType{}, Codec: "ZSTD(1)"},
}

var fieldValuesSetsColumns = []Column{
	{Name: "signal", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "source", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_context", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_name", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_data_type", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "string_value", Type: ColumnTypeString},
	{Name: "number_value", Type: ColumnTypeFloat64},
	{Name: "resource_hash", Type: ColumnTypeUInt64, Codec: "ZSTD(1)"},
	{Name: "attrs_hash", Type: ColumnTypeUInt64},
	{Name: "in_hash", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{ColumnTypeBool}}},
	{Name: "first_seen", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{DateTimeColumnType{}}}, Codec: "ZSTD(1)"},
	{Name: "last_seen", Type: SimpleAggregateFunction{FunctionName: "max", Arguments: []ColumnType{DateTimeColumnType{}}}, Codec: "ZSTD(1)"},
	{Name: "inserted_at", Type: SimpleAggregateFunction{FunctionName: "max", Arguments: []ColumnType{DateTimeColumnType{}}}, Codec: "ZSTD(1)"},
}

var fieldDaysOverLimitColumns = []Column{
	{Name: "signal", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "source", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_context", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_name", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "field_data_type", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "day", Type: ColumnTypeDate},
}

var changesColumns = []Column{
	{Name: "kind", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "signal", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "labels", Type: MapColumnType{LowCardinalityColumnType{ColumnTypeString}, ColumnTypeString}},
	{Name: "source", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "event_name", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "event_id", Type: ColumnTypeString},
	{Name: "first_reported_unix_milli", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{ColumnTypeUInt64}}},
	{Name: "last_reported_unix_milli", Type: SimpleAggregateFunction{FunctionName: "max", Arguments: []ColumnType{ColumnTypeUInt64}}},
	{Name: "metadata", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{TupleColumnType{
		ElementTypes: []ColumnType{ColumnTypeUInt64, MapColumnType{ColumnTypeString, ColumnTypeString}},
		ElementNames: []string{"unix_milli", "attributes"},
	}}}},
}
