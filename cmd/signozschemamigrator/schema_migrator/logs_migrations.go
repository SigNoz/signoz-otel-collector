package schemamigrator

import (
	"fmt"
	"strings"

	"github.com/SigNoz/signoz-otel-collector/constants"
	"github.com/SigNoz/signoz-otel-collector/utils"
)

var LogsMigrations = []SchemaMigrationRecord{
	{
		MigrationID: 1000,
		UpItems: []Operation{
			DropTableOperation{
				Database: "signoz_logs",
				Table:    "attribute_keys_bool_final_mv",
			},
			DropTableOperation{
				Database: "signoz_logs",
				Table:    "attribute_keys_float64_final_mv",
			},
			DropTableOperation{
				Database: "signoz_logs",
				Table:    "attribute_keys_string_final_mv",
			},
			DropTableOperation{
				Database: "signoz_logs",
				Table:    "resource_keys_string_final_mv",
			},
		},
		DownItems: []Operation{
			CreateMaterializedViewOperation{
				Database:  "signoz_logs",
				ViewName:  "attribute_keys_bool_final_mv",
				DestTable: "logs_attribute_keys",
				Columns: []Column{
					{Name: "name", Type: ColumnTypeString},
					{Name: "datatype", Type: ColumnTypeString},
				},
				Query: `SELECT DISTINCT
arrayJoin(mapKeys(attributes_bool)) AS name,
'Bool' AS datatype
FROM signoz_logs.logs_v2
ORDER BY name ASC`,
			},
			CreateMaterializedViewOperation{
				Database:  "signoz_logs",
				ViewName:  "attribute_keys_float64_final_mv",
				DestTable: "logs_attribute_keys",
				Columns: []Column{
					{Name: "name", Type: ColumnTypeString},
					{Name: "datatype", Type: ColumnTypeString},
				},
				Query: `SELECT DISTINCT
arrayJoin(mapKeys(attributes_number)) AS name,
'Float64' AS datatype
FROM signoz_logs.logs_v2
ORDER BY name ASC`,
			},
			CreateMaterializedViewOperation{
				Database:  "signoz_logs",
				ViewName:  "attribute_keys_string_final_mv",
				DestTable: "logs_attribute_keys",
				Columns: []Column{
					{Name: "name", Type: ColumnTypeString},
					{Name: "datatype", Type: ColumnTypeString},
				},
				Query: `SELECT DISTINCT
arrayJoin(mapKeys(attributes_string)) AS name,
'String' AS datatype
FROM signoz_logs.logs_v2
ORDER BY name ASC`,
			},
			CreateMaterializedViewOperation{
				Database:  "signoz_logs",
				ViewName:  "resource_keys_string_final_mv",
				DestTable: "logs_resource_keys",
				Columns: []Column{
					{Name: "name", Type: ColumnTypeString},
					{Name: "datatype", Type: ColumnTypeString},
				},
				Query: `SELECT DISTINCT
arrayJoin(mapKeys(resources_string)) AS name,
'String' AS datatype
FROM signoz_logs.logs_v2
ORDER BY name ASC`,
			},
		},
	},
	{
		MigrationID: 1001,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "tag_attributes_v2",
				Columns: []Column{
					{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "Delta(8), ZSTD(1)"},
					{Name: "tag_key", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "tag_type", Type: LowCardinalityColumnType{ColumnTypeString}, Codec: "ZSTD(1)"},
					{Name: "tag_data_type", Type: LowCardinalityColumnType{ColumnTypeString}, Codec: "ZSTD(1)"},
					{Name: "string_value", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "number_value", Type: NullableColumnType{ColumnTypeFloat64}, Codec: "ZSTD(1)"},
				},
				Indexes: []Index{
					{Name: "string_value_index", Expression: "string_value", Type: "ngrambf_v1(4, 1024, 3, 0)", Granularity: 1},
					{Name: "number_value_index", Expression: "number_value", Type: "minmax", Granularity: 1},
				},
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toDate(unix_milli / 1000)",
						OrderBy:     "(tag_key, tag_type, tag_data_type, string_value, number_value)",
						TTL:         "toDateTime(unix_milli / 1000) + toIntervalSecond(1296000)",
						Settings: TableSettings{
							{Name: "index_granularity", Value: "8192"},
							{Name: "ttl_only_drop_parts", Value: "1"},
							{Name: "allow_nullable_key", Value: "1"},
						},
					},
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "distributed_tag_attributes_v2",
				Columns: []Column{
					{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "Delta(8), ZSTD(1)"},
					{Name: "tag_key", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "tag_type", Type: LowCardinalityColumnType{ColumnTypeString}, Codec: "ZSTD(1)"},
					{Name: "tag_data_type", Type: LowCardinalityColumnType{ColumnTypeString}, Codec: "ZSTD(1)"},
					{Name: "string_value", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "number_value", Type: NullableColumnType{ColumnTypeFloat64}, Codec: "ZSTD(1)"},
				},
				Engine: Distributed{
					Database:    "signoz_logs",
					Table:       "tag_attributes_v2",
					ShardingKey: "cityHash64(rand())",
				},
			},
		},
		DownItems: []Operation{},
	},
	{
		MigrationID: 1002,
		UpItems: []Operation{
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_attribute_keys",
				Column: Column{
					Name:    "timestamp",
					Type:    DateTimeColumnType{},
					Default: "toDateTime(now())",
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_resource_keys",
				Column: Column{
					Name:    "timestamp",
					Type:    DateTimeColumnType{},
					Default: "toDateTime(now())",
				},
			},
			AlterTableModifyTTL{
				Database: "signoz_logs",
				Table:    "logs_attribute_keys",
				TTL:      "timestamp + INTERVAL 15 DAY",
				Settings: ModifyTTLSettings{
					MaterializeTTLAfterModify: false,
				},
			},
			AlterTableModifyTTL{
				Database: "signoz_logs",
				Table:    "logs_resource_keys",
				TTL:      "timestamp + INTERVAL 15 DAY",
				Settings: ModifyTTLSettings{
					MaterializeTTLAfterModify: false,
				},
			},
		},
		DownItems: []Operation{},
	},
	{
		MigrationID: 1003,
		UpItems: []Operation{
			AlterTableMaterializeColumn{
				Database: "signoz_logs",
				Table:    "logs_attribute_keys",
				Column: Column{
					Name: "timestamp",
				},
			},
			AlterTableMaterializeColumn{
				Database: "signoz_logs",
				Table:    "logs_resource_keys",
				Column: Column{
					Name: "timestamp",
				},
			},
		},
		DownItems: []Operation{},
	},
	{
		MigrationID: 1004,
		UpItems: []Operation{
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name:  "resource",
					Type:  JSONColumnType{MaxDynamicPaths: utils.ToPointer[uint](100)},
					Codec: "ZSTD(1)",
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name:  "resource",
					Type:  JSONColumnType{MaxDynamicPaths: utils.ToPointer[uint](100)},
					Codec: "ZSTD(1)",
				},
			},
		},
		DownItems: []Operation{
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name: "resource",
				},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name: "resource",
				},
			},
		},
	},
	{
		MigrationID: 1005,
		UpItems: []Operation{
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index:    Index{Name: "trace_id_idx", Expression: "trace_id", Type: "tokenbf_v1(10000, 5,0)", Granularity: 1},
			},
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index:    Index{Name: "span_id_idx", Expression: "span_id", Type: "tokenbf_v1(5000, 5,0)", Granularity: 1},
			},
		},
		DownItems: []Operation{
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index:    Index{Name: "trace_id_idx"},
			},
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index:    Index{Name: "span_id_idx"},
			},
		},
	},

	// JSON migrations
	{
		MigrationID: 2001,
		UpItems: []Operation{
			CreateTableOperation{
				Database: SignozMetadataDB,
				Table:    constants.LocalFieldKeysTable,
				Columns: []Column{
					{Name: "signal", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "field_context", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: constants.FieldKeysTableNameColumn, Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: constants.FieldKeysTableDataTypeColumn, Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: constants.FieldKeysTableLastSeenColumn, Type: ColumnTypeUInt64, Codec: "DoubleDelta, LZ4"},
				},
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						OrderBy:     fmt.Sprintf("(signal, field_context, %s, %s)", constants.FieldKeysTableNameColumn, constants.FieldKeysTableDataTypeColumn),
						PartitionBy: "toDate(last_seen / 1000000000)",
						TTL:         "toDateTime(last_seen / 1000000000) + toIntervalSecond(1296000)",
						Settings: TableSettings{
							{Name: "index_granularity", Value: "8192"},
							{Name: "ttl_only_drop_parts", Value: "1"},
						},
					},
				},
			},
			CreateTableOperation{
				Database: SignozMetadataDB,
				Table:    constants.DistributedFieldKeysTable,
				Columns: []Column{
					{Name: "signal", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: "field_context", Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: constants.FieldKeysTableNameColumn, Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: constants.FieldKeysTableDataTypeColumn, Type: ColumnTypeString, Codec: "ZSTD(1)"},
					{Name: constants.FieldKeysTableLastSeenColumn, Type: ColumnTypeUInt64, Codec: "DoubleDelta, LZ4"},
				},
				Engine: Distributed{
					Database:    SignozMetadataDB,
					Table:       constants.LocalFieldKeysTable,
					ShardingKey: fmt.Sprintf("cityHash64(signal, field_context, %s)", constants.FieldKeysTableNameColumn),
				},
			},
			AlterTableModifySettings{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Settings: TableSettings{
					{Name: "object_serialization_version", Value: "'v3'"},
					{Name: "object_shared_data_serialization_version", Value: "'advanced'"},
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name: constants.BodyV2Column,
					Type: JSONColumnType{
						Columns: []Column{
							{
								Name: "message",
								Type: ColumnTypeString,
							},
						},
						MaxDynamicPaths: utils.ToPointer[uint](0),
					},
					Codec: "ZSTD(1)",
				},
				After: &Column{
					Name: "body",
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name: constants.BodyV2Column,
					Type: JSONColumnType{
						Columns: []Column{
							{
								Name: "message",
								Type: ColumnTypeString,
							},
						},
						MaxDynamicPaths: utils.ToPointer[uint](0),
					},
					Codec: "ZSTD(1)",
				},
				After: &Column{
					Name: "body",
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name:  constants.BodyPromotedColumn,
					Type:  JSONColumnType{},
					Codec: "ZSTD(1)",
				},
				After: &Column{
					Name: constants.BodyV2Column,
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name:  constants.BodyPromotedColumn,
					Type:  JSONColumnType{},
					Codec: "ZSTD(1)",
				},
				After: &Column{
					Name: constants.BodyV2Column,
				},
			},
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name:        "body_v2_string_ngram_idx",
					Expression:  JSONFullTextIndexExpr(constants.BodyV2Column),
					Type:        "ngrambf_v1(4, 15000, 3, 0)",
					Granularity: 1,
				},
			},
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name:        "body_v2_string_token_idx",
					Expression:  JSONFullTextIndexExpr(constants.BodyV2Column),
					Type:        "tokenbf_v1(10000, 2, 0)",
					Granularity: 1,
				},
			},
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name:        "body_v2_paths_ngram_idx",
					Expression:  JSONPathsIndexExpr(constants.BodyV2Column),
					Type:        "ngrambf_v1(4, 15000, 3, 0)",
					Granularity: 1,
				},
			},
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name:        "body_v2_paths_token_idx",
					Expression:  JSONPathsIndexExpr(constants.BodyV2Column),
					Type:        "tokenbf_v1(10000, 2, 0)",
					Granularity: 1,
				},
			},
		},
		DownItems: []Operation{
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name: "body_v2_string_ngram_idx",
				},
			},
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name: "body_v2_string_token_idx",
				},
			},
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name: "body_v2_paths_ngram_idx",
				},
			},
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name: "body_v2_paths_token_idx",
				},
			},
			// drop from the distributed table first, otherwise distributed_logs_v2 is
			// left referencing columns that no longer exist on logs_v2
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column:   Column{Name: constants.BodyPromotedColumn},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column:   Column{Name: constants.BodyV2Column},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column:   Column{Name: constants.BodyPromotedColumn},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column:   Column{Name: constants.BodyV2Column},
			},
			DropTableOperation{
				Database: SignozMetadataDB,
				Table:    constants.DistributedFieldKeysTable,
			},
			DropTableOperation{
				Database: SignozMetadataDB,
				Table:    constants.LocalFieldKeysTable,
			},
		},
	},
	{
		MigrationID: 2002,
		UpItems: []Operation{
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name:  "inserted_at",
					Type:  DateTime64ColumnType{Precision: 3},
					Codec: "Delta(8), ZSTD(1)",
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name:  "inserted_at",
					Type:  DateTime64ColumnType{Precision: 3},
					Codec: "Delta(8), ZSTD(1)",
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name:    "created_at",
					Type:    DateTime64ColumnType{Precision: 3},
					Default: "now64(3)",
					Codec:   "Delta(8), ZSTD(1)",
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name:    "created_at",
					Type:    DateTime64ColumnType{Precision: 3},
					Default: "now64(3)",
					Codec:   "Delta(8), ZSTD(1)",
				},
			},
		},
		DownItems: []Operation{
			// drop from the distributed tables first, otherwise they are
			// left referencing columns that no longer exist on the local tables
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column:   Column{Name: "inserted_at"},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column:   Column{Name: "inserted_at"},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column:   Column{Name: "created_at"},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column:   Column{Name: "created_at"},
			},
		},
	},
	{
		MigrationID: 2003,
		UpItems: []Operation{
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name:  "event_name",
					Type:  LowCardinalityColumnType{ColumnTypeString},
					Codec: "ZSTD(1)",
				},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name:  "event_name",
					Type:  LowCardinalityColumnType{ColumnTypeString},
					Codec: "ZSTD(1)",
				},
			},
		},
		DownItems: []Operation{
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column:   Column{Name: "event_name"},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column:   Column{Name: "event_name"},
			},
		},
	},
	{
		// Expression must match the query builder's LOWER(body_v2.message) to be used.
		MigrationID: 2004,
		UpItems: []Operation{
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name:        "body_v2_message_token_idx",
					Expression:  fmt.Sprintf("lower(%s.message)", constants.BodyV2Column),
					Type:        "tokenbf_v1(10000, 2, 0)",
					Granularity: 1,
				},
			},
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name:        "body_v2_message_ngram_idx",
					Expression:  fmt.Sprintf("lower(%s.message)", constants.BodyV2Column),
					Type:        "ngrambf_v1(4, 15000, 3, 0)",
					Granularity: 1,
				},
			},
		},
		DownItems: []Operation{
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index:    Index{Name: "body_v2_message_token_idx"},
			},
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index:    Index{Name: "body_v2_message_ngram_idx"},
			},
		},
	},
	{
		MigrationID: 2005,
		UpItems: []Operation{
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name:  "attributes",
					Type:  JSONColumnType{MaxDynamicPaths: utils.ToPointer[uint](0)},
					Codec: "ZSTD(1)",
				},
				After: &Column{Name: "attributes_bool"},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name:  "attributes",
					Type:  JSONColumnType{MaxDynamicPaths: utils.ToPointer[uint](0)},
					Codec: "ZSTD(1)",
				},
				After: &Column{Name: "attributes_bool"},
			},
		},
		DownItems: []Operation{
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column:   Column{Name: "attributes"},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column:   Column{Name: "attributes"},
			},
		},
	},
	{
		MigrationID: 2006,
		UpItems: []Operation{
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name:        "attributes_paths_tokenbf",
					Expression:  JSONPathsIndexExpr("attributes"),
					Type:        "tokenbf_v1(1024, 2, 0)",
					Granularity: 1,
				},
			},
		},
		DownItems: []Operation{
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index:    Index{Name: "attributes_paths_tokenbf"},
			},
		},
	},
	{
		MigrationID: 2007,
		UpItems: []Operation{
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column: Column{
					Name:  "attributes_promoted",
					Type:  JSONColumnType{},
					Codec: "ZSTD(1)",
				},
				After: &Column{Name: "attributes"},
			},
			AlterTableAddColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column: Column{
					Name:  "attributes_promoted",
					Type:  JSONColumnType{},
					Codec: "ZSTD(1)",
				},
				After: &Column{Name: "attributes"},
			},
		},
		DownItems: []Operation{
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "distributed_logs_v2",
				Column:   Column{Name: "attributes_promoted"},
			},
			AlterTableDropColumn{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Column:   Column{Name: "attributes_promoted"},
			},
		},
	},
	{
		MigrationID: 2008,
		UpItems: []Operation{
			AlterTableAddIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index: Index{
					Name:        "attributes_promoted_paths_tokenbf",
					Expression:  JSONPathsIndexExpr("attributes_promoted"),
					Type:        "tokenbf_v1(1024, 2, 0)",
					Granularity: 1,
				},
			},
		},
		DownItems: []Operation{
			AlterTableDropIndex{
				Database: "signoz_logs",
				Table:    "logs_v2",
				Index:    Index{Name: "attributes_promoted_paths_tokenbf"},
			},
		},
	},
	{
		MigrationID: 2009,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "log_pattern_mappings",
				Columns:  logPatternMappingsColumns,
				Engine: MergeTree{
					PartitionBy: "toDate(timestamp / 1000000000)",
					OrderBy:     "(ts_bucket_start, pattern_id, resource_fingerprint, timestamp, log_id)",
					TTL:         "toDateTime(timestamp / 1000000000) + toIntervalDay(15)",
					Settings:    TableSettings{{Name: "ttl_only_drop_parts", Value: "1"}},
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "distributed_log_pattern_mappings",
				Columns:  logPatternMappingsColumns,
				Engine: Distributed{
					Database:    "signoz_logs",
					Table:       "log_pattern_mappings",
					ShardingKey: "cityHash64(log_id)",
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "log_pattern_templates",
				Columns:  logPatternTemplatesColumns,
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toDate(ts_bucket_start)",
						OrderBy:     "(ts_bucket_start, pattern_id)",
						TTL:         "toDateTime(ts_bucket_start) + toIntervalDay(15)",
						Settings:    TableSettings{{Name: "ttl_only_drop_parts", Value: "1"}},
					},
					Version: "updated_at",
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "distributed_log_pattern_templates",
				Columns:  logPatternTemplatesColumns,
				Engine: Distributed{
					Database:    "signoz_logs",
					Table:       "log_pattern_templates",
					ShardingKey: "cityHash64(pattern_id)",
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "log_pattern_evolutions",
				Columns:  logPatternEvolutionsColumns,
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toDate(timestamp / 1000000000)",
						OrderBy:     "(instance_id, from_id)",
						TTL:         "toDateTime(timestamp / 1000000000) + toIntervalDay(15)",
						Settings:    TableSettings{{Name: "ttl_only_drop_parts", Value: "1"}},
					},
					Version: "timestamp",
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "distributed_log_pattern_evolutions",
				Columns:  logPatternEvolutionsColumns,
				Engine: Distributed{
					Database:    "signoz_logs",
					Table:       "log_pattern_evolutions",
					ShardingKey: "cityHash64(instance_id, from_id)",
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "log_pattern_snapshots",
				Columns:  logPatternSnapshotsColumns,
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toDate(timestamp / 1000000000)",
						OrderBy:     "instance_id",
						TTL:         "toDateTime(timestamp / 1000000000) + toIntervalDay(1)",
						Settings:    TableSettings{{Name: "ttl_only_drop_parts", Value: "1"}},
					},
					Version: "timestamp",
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "distributed_log_pattern_snapshots",
				Columns:  logPatternSnapshotsColumns,
				Engine: Distributed{
					Database:    "signoz_logs",
					Table:       "log_pattern_snapshots",
					ShardingKey: "cityHash64(instance_id)",
				},
			},
			CreateTableOperation{
				Database: "signoz_logs",
				Table:    "log_pattern_resolutions",
				Columns:  logPatternResolutionsColumns,
				Engine:   MergeTree{OrderBy: "from_id"},
			},
			// Each node rebuilds its own full copy from every shard's evolutions.
			CreateRefreshableMaterializedViewOperation{
				Database:     "signoz_logs",
				ViewName:     "log_pattern_resolutions_mv",
				DestTable:    "log_pattern_resolutions",
				RefreshEvery: "1 MINUTE",
				RandomizeFor: "10 SECOND",
				Columns:      logPatternResolutionsColumns,
				Query:        logPatternResolutionsQuery(4),
			},
		},
		DownItems: []Operation{
			DropTableOperation{Database: "signoz_logs", Table: "log_pattern_resolutions_mv"},
			DropTableOperation{Database: "signoz_logs", Table: "log_pattern_resolutions"},
			DropTableOperation{Database: "signoz_logs", Table: "distributed_log_pattern_snapshots"},
			DropTableOperation{Database: "signoz_logs", Table: "log_pattern_snapshots"},
			DropTableOperation{Database: "signoz_logs", Table: "distributed_log_pattern_evolutions"},
			DropTableOperation{Database: "signoz_logs", Table: "log_pattern_evolutions"},
			DropTableOperation{Database: "signoz_logs", Table: "distributed_log_pattern_templates"},
			DropTableOperation{Database: "signoz_logs", Table: "log_pattern_templates"},
			DropTableOperation{Database: "signoz_logs", Table: "distributed_log_pattern_mappings"},
			DropTableOperation{Database: "signoz_logs", Table: "log_pattern_mappings"},
		},
	},
	// Next migration id will be 2010
}

var logPatternMappingsColumns = []Column{
	{Name: "ts_bucket_start", Type: ColumnTypeUInt64, Codec: "DoubleDelta, LZ4"},
	{Name: "pattern_id", Type: ColumnTypeUInt64},
	{Name: "resource_fingerprint", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "timestamp", Type: ColumnTypeUInt64, Codec: "DoubleDelta, LZ4"},
	{Name: "log_id", Type: ColumnTypeString, Codec: "ZSTD(1)"},
	{Name: "instance_id", Type: LowCardinalityColumnType{ColumnTypeString}},
}

var logPatternTemplatesColumns = []Column{
	{Name: "ts_bucket_start", Type: ColumnTypeUInt64, Codec: "DoubleDelta, LZ4"},
	{Name: "pattern_id", Type: ColumnTypeUInt64},
	{Name: "template", Type: ColumnTypeString, Codec: "ZSTD(1)"},
	{Name: "updated_at", Type: DateTimeColumnType{}, Default: "now()"},
}

var logPatternEvolutionsColumns = []Column{
	{Name: "instance_id", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "from_id", Type: ColumnTypeUInt64},
	{Name: "to_id", Type: ColumnTypeUInt64},
	{Name: "timestamp", Type: ColumnTypeUInt64},
}

var logPatternSnapshotsColumns = []Column{
	{Name: "instance_id", Type: LowCardinalityColumnType{ColumnTypeString}},
	{Name: "timestamp", Type: ColumnTypeUInt64},
	{Name: "state", Type: ColumnTypeString, Codec: "ZSTD(3)"},
}

var logPatternResolutionsColumns = []Column{
	{Name: "from_id", Type: ColumnTypeUInt64},
	{Name: "to_id", Type: ColumnTypeUInt64},
}

// logPatternResolutionsQuery resolves every widened pattern by vote. The
// collectors that widened a pattern each vote for where their widening
// resolves in the previous round; the pattern resolves to a target at least
// half of them chose, alone at the top, else stays. Each round reaches one
// widening further along the chains; the first round starts from the last
// refresh's result, so longer chains settle over several refreshes.
func logPatternResolutionsQuery(rounds int) string {
	var q strings.Builder
	q.WriteString(`WITH
	widenings AS (
		SELECT instance_id, from_id, argMax(to_id, timestamp) AS to_id
		FROM signoz_logs.distributed_log_pattern_evolutions
		GROUP BY instance_id, from_id
	),
	round_0 AS (
		SELECT DISTINCT w.from_id AS pattern_id, if(ifNull(last.from_id, 0) = 0, w.from_id, last.to_id) AS resolved
		FROM widenings AS w
		LEFT JOIN signoz_logs.log_pattern_resolutions AS last ON last.from_id = w.from_id
	)`)
	for r := 1; r <= rounds; r++ {
		fmt.Fprintf(&q, `,
	round_%d AS (
		SELECT pattern_id, if(2 * top.2 >= voters AND top.2 > runner_up, top.1, pattern_id) AS resolved
		FROM (
			SELECT pattern_id, sum(votes) AS voters,
				arraySort(v -> -v.2, groupArray((vote, votes))) AS ranked,
				ranked[1] AS top, if(length(ranked) > 1, ranked[2].2, 0) AS runner_up
			FROM (
				SELECT w.from_id AS pattern_id, if(ifNull(prev.pattern_id, 0) = 0, w.to_id, prev.resolved) AS vote, count() AS votes
				FROM widenings AS w
				LEFT JOIN round_%d AS prev ON prev.pattern_id = w.to_id
				GROUP BY pattern_id, vote
			)
			GROUP BY pattern_id
		)
	)`, r, r-1)
	}
	fmt.Fprintf(&q, `
SELECT pattern_id AS from_id, resolved AS to_id FROM round_%d WHERE resolved != pattern_id`, rounds)
	return q.String()
}
