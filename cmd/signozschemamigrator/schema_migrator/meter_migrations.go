package schemamigrator

var reducedDimensionsColumns = []Column{
	{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "DoubleDelta, ZSTD(1)"},
	{Name: "meter_fingerprint", Type: ColumnTypeUInt64, Codec: "ZSTD(1)"},
	{Name: "meter_dimensions", Type: ColumnTypeString, Codec: "ZSTD(5)"},
}

var reducedSamplesRawColumns = []Column{
	{Name: "meter_fingerprint", Type: ColumnTypeUInt64, Codec: "ZSTD(1)"},
	{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "DoubleDelta, ZSTD(1)"},
	{Name: "value", Type: SimpleAggregateFunction{FunctionName: "max", Arguments: []ColumnType{ColumnTypeUInt64}}, Codec: "ZSTD(1)"},
}

var MeterMigrations = []SchemaMigrationRecord{
	{
		MigrationID: 1,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_meter",
				Table:    "samples",
				Columns: []Column{
					{Name: "temporality", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'Unspecified'"},
					{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
					{Name: "description", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "unit", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "type", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "is_monotonic", Type: ColumnTypeBool, Default: "false"},
					{Name: "labels", Type: ColumnTypeString, Codec: "ZSTD(5)"},
					{Name: "fingerprint", Type: ColumnTypeUInt64, Codec: "Delta(8), ZSTD(1)"},
					{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "DoubleDelta, ZSTD(1)"},
					{Name: "value", Type: ColumnTypeFloat64, Codec: "Gorilla, ZSTD(1)"},
				},
				Engine: MergeTree{
					PartitionBy: "toYYYYMM(toDateTime(intDiv(unix_milli, 1000)))",
					OrderBy:     "(temporality, metric_name, fingerprint, toDayOfMonth(toDateTime(intDiv(unix_milli, 1000))))",
					TTL:         "toDateTime(intDiv(unix_milli, 1000)) + toIntervalYear(1)",
					Settings: TableSettings{
						{Name: "index_granularity", Value: "8192"},
						{Name: "ttl_only_drop_parts", Value: "1"},
					},
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_meter",
				Table:    "samples",
			},
		},
	},
	{
		MigrationID: 2,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_meter",
				Table:    "distributed_samples",
				Columns: []Column{
					{Name: "temporality", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'Unspecified'"},
					{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
					{Name: "description", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "unit", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "type", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "is_monotonic", Type: ColumnTypeBool, Default: "false"},
					{Name: "labels", Type: ColumnTypeString, Codec: "ZSTD(5)"},
					{Name: "fingerprint", Type: ColumnTypeUInt64, Codec: "Delta(8), ZSTD(1)"},
					{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "DoubleDelta, ZSTD(1)"},
					{Name: "value", Type: ColumnTypeFloat64, Codec: "Gorilla, ZSTD(1)"},
				},
				Engine: Distributed{
					Database:    "signoz_meter",
					Table:       "samples",
					ShardingKey: "cityHash64(temporality, metric_name, fingerprint)",
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_meter",
				Table:    "distributed_samples",
			},
		},
	},
	{
		MigrationID: 3,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_meter",
				Table:    "samples_agg_1d",
				Columns: []Column{
					{Name: "temporality", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'Unspecified'"},
					{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
					{Name: "description", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
					{Name: "unit", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
					{Name: "type", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
					{Name: "is_monotonic", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeBool}}, Default: "false"},
					{Name: "labels", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeString}}, Codec: "ZSTD(5)"},
					{Name: "fingerprint", Type: ColumnTypeUInt64, Codec: "Delta(8), ZSTD(1)"},
					{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "DoubleDelta, ZSTD(1)"},
					{Name: "last", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "min", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "max", Type: SimpleAggregateFunction{FunctionName: "max", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "sum", Type: SimpleAggregateFunction{FunctionName: "sum", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "count", Type: SimpleAggregateFunction{FunctionName: "sum", Arguments: []ColumnType{ColumnTypeUInt64}}, Codec: "ZSTD(1)"},
				},
				Engine: AggregatingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toYYYYMM(toDateTime(intDiv(unix_milli, 1000)))",
						OrderBy:     "(temporality, metric_name, fingerprint, toDayOfMonth(toDateTime(intDiv(unix_milli, 1000))))",
						TTL:         "toDateTime(intDiv(unix_milli, 1000)) + toIntervalYear(1)",
						Settings: TableSettings{
							{Name: "index_granularity", Value: "8192"},
							{Name: "ttl_only_drop_parts", Value: "1"},
						},
					},
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_meter",
				Table:    "samples_agg_1d",
			},
		},
	},
	{
		MigrationID: 4,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_meter",
				Table:    "distributed_samples_agg_1d",
				Columns: []Column{
					{Name: "temporality", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'Unspecified'"},
					{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
					{Name: "description", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
					{Name: "unit", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
					{Name: "type", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
					{Name: "is_monotonic", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeBool}}, Default: "false"},
					{Name: "labels", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeString}}, Codec: "ZSTD(5)"},
					{Name: "fingerprint", Type: ColumnTypeUInt64, Codec: "Delta(8), ZSTD(1)"},
					{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "DoubleDelta, ZSTD(1)"},
					{Name: "last", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "min", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "max", Type: SimpleAggregateFunction{FunctionName: "max", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "sum", Type: SimpleAggregateFunction{FunctionName: "sum", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "count", Type: SimpleAggregateFunction{FunctionName: "sum", Arguments: []ColumnType{ColumnTypeUInt64}}, Codec: "ZSTD(1)"},
				},
				Engine: Distributed{
					Database:    "signoz_meter",
					Table:       "samples_agg_1d",
					ShardingKey: "cityHash64(temporality, metric_name, fingerprint)",
				},
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_meter",
				Table:    "distributed_samples_agg_1d",
			},
		},
	},
	{
		MigrationID: 5,
		UpItems: []Operation{
			CreateMaterializedViewOperation{
				Database:  "signoz_meter",
				ViewName:  "samples_agg_1d_mv",
				DestTable: "samples_agg_1d",
				Columns: []Column{
					{Name: "temporality", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'Unspecified'"},
					{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
					{Name: "description", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "unit", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "type", Type: LowCardinalityColumnType{ColumnTypeString}, Default: "'default'"},
					{Name: "is_monotonic", Type: ColumnTypeBool, Default: "false"},
					{Name: "labels", Type: ColumnTypeString, Codec: "ZSTD(5)"},
					{Name: "fingerprint", Type: ColumnTypeUInt64, Codec: "Delta(8), ZSTD(1)"},
					{Name: "unix_milli", Type: ColumnTypeInt64, Codec: "DoubleDelta, ZSTD(1)"},
					{Name: "last", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "min", Type: SimpleAggregateFunction{FunctionName: "min", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "max", Type: SimpleAggregateFunction{FunctionName: "max", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "sum", Type: SimpleAggregateFunction{FunctionName: "sum", Arguments: []ColumnType{ColumnTypeFloat64}}, Codec: "ZSTD(1)"},
					{Name: "count", Type: SimpleAggregateFunction{FunctionName: "sum", Arguments: []ColumnType{ColumnTypeUInt64}}, Codec: "ZSTD(1)"},
				},
				Query: `SELECT
							temporality,
							metric_name,
							description,
							unit,
							type,
							is_monotonic,
							labels,
							fingerprint,
							intDiv(unix_milli,86400000) * 86400000 as unix_milli,
							anyLast(value) as last,
							min(value) as min,
							max(value) as max,
							sum(value) as sum,
							count(*) as count
						FROM signoz_meter.samples
						GROUP BY
							temporality,
							metric_name,
							fingerprint,
							description,
							unit,
							type,
							is_monotonic,
							labels,
							unix_milli;`,
			},
		},
		DownItems: []Operation{
			DropTableOperation{
				Database: "signoz_meter",
				Table:    "samples_agg_1d_mv",
			},
		},
	},
	{
		MigrationID: 6,
		UpItems: []Operation{
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "samples_agg_1d",
				Column:   Column{Name: "description", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "samples_agg_1d",
				Column:   Column{Name: "unit", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "samples_agg_1d",
				Column:   Column{Name: "type", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "samples_agg_1d",
				Column:   Column{Name: "is_monotonic", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeBool}}, Default: "false"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "samples_agg_1d",
				Column:   Column{Name: "labels", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeString}}, Codec: "ZSTD(5)"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "distributed_samples_agg_1d",
				Column:   Column{Name: "description", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "distributed_samples_agg_1d",
				Column:   Column{Name: "unit", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "distributed_samples_agg_1d",
				Column:   Column{Name: "type", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{LowCardinalityColumnType{ColumnTypeString}}}, Default: "'default'"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "distributed_samples_agg_1d",
				Column:   Column{Name: "is_monotonic", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeBool}}, Default: "false"},
			},
			AlterTableModifyColumn{
				Database: "signoz_meter",
				Table:    "distributed_samples_agg_1d",
				Column:   Column{Name: "labels", Type: SimpleAggregateFunction{FunctionName: "anyLast", Arguments: []ColumnType{ColumnTypeString}}, Codec: "ZSTD(5)"},
			},
		},
		DownItems: []Operation{},
	},
	{
		MigrationID: 7,
		UpItems: []Operation{
			CreateTableOperation{
				Database: "signoz_meter",
				Table:    "reduced_dimensions",
				Columns:  reducedDimensionsColumns,
				Engine: ReplacingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toYYYYMM(toDateTime(intDiv(unix_milli, 1000)))",
						OrderBy:     "(unix_milli, meter_fingerprint)",
						TTL:         "toDateTime(intDiv(unix_milli, 1000)) + toIntervalYear(1)",
						Settings: TableSettings{
							{Name: "index_granularity", Value: "8192"},
							{Name: "ttl_only_drop_parts", Value: "1"},
						},
					},
				},
			},
			CreateTableOperation{
				Database: "signoz_meter",
				Table:    "distributed_reduced_dimensions",
				Columns:  reducedDimensionsColumns,
				Engine: Distributed{
					Database:    "signoz_meter",
					Table:       "reduced_dimensions",
					ShardingKey: "rand()",
				},
			},
			CreateMaterializedViewOperation{
				Database:  "signoz_meter",
				ViewName:  "reduced_dimensions_mv",
				DestTable: "reduced_dimensions",
				Columns:   reducedDimensionsColumns,
				Query: `SELECT
							unix_milli,
							__meter_fingerprint AS meter_fingerprint,
							any(__meter_dimensions) AS meter_dimensions
						FROM signoz_metrics.time_series_v4_buffer
						WHERE is_reduced = true AND __meter_fingerprint != 0
						GROUP BY unix_milli, __meter_fingerprint`,
			},
			CreateTableOperation{
				Database: "signoz_meter",
				Table:    "reduced_samples_raw",
				Columns:  reducedSamplesRawColumns,
				Engine: AggregatingMergeTree{
					MergeTree: MergeTree{
						PartitionBy: "toYYYYMM(toDateTime(intDiv(unix_milli, 1000)))",
						OrderBy:     "(meter_fingerprint, unix_milli)",
						TTL:         "toDateTime(intDiv(unix_milli, 1000)) + toIntervalYear(1)",
						Settings: TableSettings{
							{Name: "index_granularity", Value: "8192"},
							{Name: "ttl_only_drop_parts", Value: "1"},
						},
					},
				},
			},
			CreateTableOperation{
				Database: "signoz_meter",
				Table:    "distributed_reduced_samples_raw",
				Columns:  reducedSamplesRawColumns,
				Engine: Distributed{
					Database:    "signoz_meter",
					Table:       "reduced_samples_raw",
					ShardingKey: "rand()",
				},
			},
			// Every hour, counts the reduced rows of the hour that ended an hour
			// ago and, again, of the two hours before it. Repeated counts of an
			// hour merge with max in reduced_samples_raw. RANDOMIZE FOR is
			// centered on the scheduled time; the offset keeps each start inside
			// the hour it counts from.
			CreateRefreshableMaterializedViewOperation{
				Database:     "signoz_meter",
				ViewName:     "reduced_samples_raw_mv",
				DestTable:    "reduced_samples_raw",
				Columns:      reducedSamplesRawColumns,
				RefreshEvery: "1 HOUR",
				Offset:       "5 MINUTE",
				RandomizeFor: "5 MINUTE",
				Append:       true,
				Empty:        true,
				Query: `WITH toInt64(toUnixTimestamp(toStartOfHour(now()))) * 1000 - 7200000 AS last_hour
						SELECT
							__meter_fingerprint AS meter_fingerprint,
							counted_hour AS unix_milli,
							count() AS value
						FROM
						(
							SELECT __meter_fingerprint, intDiv(unix_milli, 3600000) * 3600000 AS counted_hour
							FROM signoz_metrics.samples_v4_reduced_last_60s FINAL
							WHERE unix_milli >= last_hour - 7200000 AND unix_milli < last_hour + 3600000
								AND __meter_fingerprint != 0
								AND NOT match(metric_name, '^(signoz|otelcol)')
							UNION ALL
							SELECT __meter_fingerprint, intDiv(unix_milli, 3600000) * 3600000 AS counted_hour
							FROM signoz_metrics.samples_v4_reduced_sum_60s FINAL
							WHERE unix_milli >= last_hour - 7200000 AND unix_milli < last_hour + 3600000
								AND __meter_fingerprint != 0
								AND NOT match(metric_name, '^(signoz|otelcol)')
						)
						GROUP BY __meter_fingerprint, counted_hour`,
			},
			// Readers call reduced_samples(start_ms = ..., end_ms = ...). Each
			// hour is stamped two hours after it starts, when it is first counted.
			CreateViewOperation{
				Database: "signoz_meter",
				ViewName: "reduced_samples",
				Query: `SELECT
							'Delta' AS temporality,
							'signoz.meter.metric.datapoint.count' AS metric_name,
							'The number of data points indexed.' AS description,
							'1' AS unit,
							'Sum' AS type,
							true AS is_monotonic,
							if(dimensions.meter_dimensions = '', '{"signoz.metric.reduced":"true"}',
								JSONMergePatch(dimensions.meter_dimensions, '{"signoz.metric.reduced":"true"}')) AS labels,
							counts.meter_fingerprint AS fingerprint,
							counts.unix_milli + 7200000 AS unix_milli,
							toFloat64(counts.value) AS value
						FROM
						(
							SELECT meter_fingerprint, unix_milli, sum(value) AS value
							FROM
							(
								SELECT meter_fingerprint, unix_milli, max(value) AS value
								FROM signoz_meter.distributed_reduced_samples_raw
								WHERE unix_milli >= {start_ms:Int64} - 7200000 AND unix_milli < {end_ms:Int64} - 7200000
								GROUP BY _shard_num, meter_fingerprint, unix_milli
							)
							GROUP BY meter_fingerprint, unix_milli
						) AS counts
						LEFT JOIN
						(
							SELECT unix_milli, meter_fingerprint, any(meter_dimensions) AS meter_dimensions
							FROM signoz_meter.distributed_reduced_dimensions
							WHERE unix_milli >= {start_ms:Int64} - 7200000 AND unix_milli < {end_ms:Int64} - 7200000
							GROUP BY unix_milli, meter_fingerprint
						) AS dimensions
						ON counts.meter_fingerprint = dimensions.meter_fingerprint AND counts.unix_milli = dimensions.unix_milli`,
			},
		},
		DownItems: []Operation{
			DropTableOperation{Database: "signoz_meter", Table: "reduced_samples"},
			DropTableOperation{Database: "signoz_meter", Table: "reduced_samples_raw_mv"},
			DropTableOperation{Database: "signoz_meter", Table: "distributed_reduced_samples_raw"},
			DropTableOperation{Database: "signoz_meter", Table: "reduced_samples_raw"},
			DropTableOperation{Database: "signoz_meter", Table: "reduced_dimensions_mv"},
			DropTableOperation{Database: "signoz_meter", Table: "distributed_reduced_dimensions"},
			DropTableOperation{Database: "signoz_meter", Table: "reduced_dimensions"},
		},
	},
	{
		MigrationID: 8,
		UpItems: []Operation{
			ModifyQueryMaterializedViewOperation{
				Database: "signoz_meter",
				ViewName: "reduced_samples_raw_mv",
				Query: `WITH toInt64(toUnixTimestamp(toStartOfHour(now()))) * 1000 - 7200000 AS last_hour
						SELECT
							__meter_fingerprint AS meter_fingerprint,
							counted_hour AS unix_milli,
							count() AS value
						FROM
						(
							SELECT __meter_fingerprint, intDiv(unix_milli, 3600000) * 3600000 AS counted_hour
							FROM signoz_metrics.samples_v4_reduced_last_60s FINAL
							WHERE unix_milli >= last_hour - 7200000 AND unix_milli < last_hour + 3600000
								AND __meter_fingerprint != 0
							UNION ALL
							SELECT __meter_fingerprint, intDiv(unix_milli, 3600000) * 3600000 AS counted_hour
							FROM signoz_metrics.samples_v4_reduced_sum_60s FINAL
							WHERE unix_milli >= last_hour - 7200000 AND unix_milli < last_hour + 3600000
								AND __meter_fingerprint != 0
						)
						GROUP BY __meter_fingerprint, counted_hour`,
			},
		},
		DownItems: []Operation{
			ModifyQueryMaterializedViewOperation{
				Database: "signoz_meter",
				ViewName: "reduced_samples_raw_mv",
				Query: `WITH toInt64(toUnixTimestamp(toStartOfHour(now()))) * 1000 - 7200000 AS last_hour
						SELECT
							__meter_fingerprint AS meter_fingerprint,
							counted_hour AS unix_milli,
							count() AS value
						FROM
						(
							SELECT __meter_fingerprint, intDiv(unix_milli, 3600000) * 3600000 AS counted_hour
							FROM signoz_metrics.samples_v4_reduced_last_60s FINAL
							WHERE unix_milli >= last_hour - 7200000 AND unix_milli < last_hour + 3600000
								AND __meter_fingerprint != 0
								AND NOT match(metric_name, '^(signoz|otelcol)')
							UNION ALL
							SELECT __meter_fingerprint, intDiv(unix_milli, 3600000) * 3600000 AS counted_hour
							FROM signoz_metrics.samples_v4_reduced_sum_60s FINAL
							WHERE unix_milli >= last_hour - 7200000 AND unix_milli < last_hour + 3600000
								AND __meter_fingerprint != 0
								AND NOT match(metric_name, '^(signoz|otelcol)')
						)
						GROUP BY __meter_fingerprint, counted_hour`,
			},
		},
	},
}
