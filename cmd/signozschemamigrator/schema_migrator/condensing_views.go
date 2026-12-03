package schemamigrator

// The condensing views write the 60s reduced tables. Migration 1008 created
// them; migration 1014 adds _v2 views that also carry __meter_fingerprint,
// and migration 1015 drops the 1008 views.

func condensingViewName(base string, withMeterFingerprint bool) string {
	if withMeterFingerprint {
		return base + "_v2_mv"
	}
	return base + "_mv"
}

// withMeterFingerprintColumn inserts __meter_fingerprint before computed_at.
func withMeterFingerprintColumn(withMeterFingerprint bool, columns []Column) []Column {
	if !withMeterFingerprint {
		return columns
	}
	last := len(columns) - 1
	return append(append(columns[:last:last], Column{Name: "__meter_fingerprint", Type: ColumnTypeUInt64}), columns[last])
}

func ifMeterFingerprint(withMeterFingerprint bool, fragment string) string {
	if withMeterFingerprint {
		return fragment
	}
	return ""
}

func condensingLast60sView(withMeterFingerprint bool) CreateRefreshableMaterializedViewOperation {
	return CreateRefreshableMaterializedViewOperation{
		Database:     "signoz_metrics",
		ViewName:     condensingViewName("samples_v4_reduced_last_60s", withMeterFingerprint),
		DestTable:    "samples_v4_reduced_last_60s",
		RefreshEvery: "1 MINUTE",
		RandomizeFor: "10 SECOND",
		Append:       true,
		Empty:        true,
		Columns: withMeterFingerprintColumn(withMeterFingerprint, []Column{
			{Name: "env", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "temporality", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "reduced_fingerprint", Type: ColumnTypeUInt64},
			{Name: "unix_milli", Type: ColumnTypeInt64},
			{Name: "sum_last", Type: ColumnTypeFloat64},
			{Name: "min", Type: ColumnTypeFloat64},
			{Name: "max", Type: ColumnTypeFloat64},
			{Name: "sum_values", Type: ColumnTypeFloat64},
			{Name: "count_series", Type: ColumnTypeUInt64},
			{Name: "count_samples", Type: ColumnTypeUInt64},
			{Name: "computed_at", Type: DateTimeColumnType{}},
		}),
		// gauges and non-monotonic cumulative sums (UpDownCounters): last value
		// per series per 60s bucket, then aggregated across series. only whole
		// buckets are emitted (scan reaches now-11m, emit bucket_unix_milli >=
		// now-10m) so the latest computed_at row is never a truncated sliver.
		// the bucket alias must NOT be named unix_milli: it would shadow the
		// source column inside argMax/min/max and break the aggregation.
		Query: `SELECT
							env,
							temporality,
							metric_name,
							reduced_fingerprint,
							bucket_unix_milli AS unix_milli,
							sum(last) AS sum_last,
							min(min_value) AS min,
							max(max_value) AS max,
							sum(sum_value) AS sum_values,
							count() AS count_series,
							sum(num_values) AS count_samples,
` +
			ifMeterFingerprint(withMeterFingerprint, "\t\t\t\t\t\t\tany(__meter_fingerprint) AS __meter_fingerprint,\n") +
			`							now() AS computed_at
						FROM
						(
							SELECT
								env,
								temporality,
								metric_name,
								reduced_fingerprint,
								fingerprint,
								intDiv(unix_milli, 60000) * 60000 AS bucket_unix_milli,
								argMax(value, unix_milli) AS last,
								min(value) AS min_value,
								max(value) AS max_value,
								sum(value) AS sum_value,
								count(value) AS num_values` +
			ifMeterFingerprint(withMeterFingerprint, ",\n\t\t\t\t\t\t\t\tany(__meter_fingerprint) AS __meter_fingerprint") +
			`
							FROM signoz_metrics.samples_v4_buffer
							PREWHERE reduced_fingerprint != 0
							WHERE (bitAnd(flags, 1) = 0)
								AND ((temporality = 'Unspecified') OR ((temporality = 'Cumulative') AND (is_monotonic = false)))
								AND (unix_milli < (toUnixTimestamp(now() - toIntervalSecond(120)) * 1000))
								AND (unix_milli >= (toUnixTimestamp(now() - toIntervalMinute(11)) * 1000))
							GROUP BY
								env,
								temporality,
								metric_name,
								reduced_fingerprint,
								fingerprint,
								bucket_unix_milli
						)
						WHERE bucket_unix_milli >= (toUnixTimestamp(now() - toIntervalMinute(10)) * 1000)
						GROUP BY
							env,
							temporality,
							metric_name,
							reduced_fingerprint,
							bucket_unix_milli`,
	}
}

func condensingSum60sDeltaView(withMeterFingerprint bool) CreateRefreshableMaterializedViewOperation {
	return CreateRefreshableMaterializedViewOperation{
		Database:     "signoz_metrics",
		ViewName:     condensingViewName("samples_v4_reduced_sum_60s_delta", withMeterFingerprint),
		DestTable:    "samples_v4_reduced_sum_60s",
		RefreshEvery: "1 MINUTE",
		RandomizeFor: "10 SECOND",
		Append:       true,
		Empty:        true,
		Columns: withMeterFingerprintColumn(withMeterFingerprint, []Column{
			{Name: "env", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "temporality", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "reduced_fingerprint", Type: ColumnTypeUInt64},
			{Name: "unix_milli", Type: ColumnTypeInt64},
			{Name: "sum", Type: ColumnTypeFloat64},
			{Name: "count_series", Type: ColumnTypeUInt64},
			{Name: "count_samples", Type: ColumnTypeUInt64},
			{Name: "computed_at", Type: DateTimeColumnType{}},
		}),
		// delta sums commute: per-series sum within the bucket, then sum across
		// series. only whole buckets are emitted (scan reaches now-11m, emit
		// bucket_unix_milli >= now-10m) so the latest computed_at row is never a
		// truncated sliver.
		Query: `SELECT
							env,
							temporality,
							metric_name,
							reduced_fingerprint,
							bucket_unix_milli AS unix_milli,
							sum(series_sum) AS sum,
							count() AS count_series,
							sum(num_values) AS count_samples,
` +
			ifMeterFingerprint(withMeterFingerprint, "\t\t\t\t\t\t\tany(__meter_fingerprint) AS __meter_fingerprint,\n") +
			`							now() AS computed_at
						FROM
						(
							SELECT
								env,
								temporality,
								metric_name,
								reduced_fingerprint,
								fingerprint,
								intDiv(unix_milli, 60000) * 60000 AS bucket_unix_milli,
								sum(value) AS series_sum,
								count(value) AS num_values` +
			ifMeterFingerprint(withMeterFingerprint, ",\n\t\t\t\t\t\t\t\tany(__meter_fingerprint) AS __meter_fingerprint") +
			`
							FROM signoz_metrics.samples_v4_buffer
							PREWHERE reduced_fingerprint != 0
							WHERE (bitAnd(flags, 1) = 0)
								AND (temporality = 'Delta')
								AND (unix_milli < (toUnixTimestamp(now() - toIntervalSecond(120)) * 1000))
								AND (unix_milli >= (toUnixTimestamp(now() - toIntervalMinute(11)) * 1000))
							GROUP BY
								env,
								temporality,
								metric_name,
								reduced_fingerprint,
								fingerprint,
								bucket_unix_milli
						)
						WHERE bucket_unix_milli >= (toUnixTimestamp(now() - toIntervalMinute(10)) * 1000)
						GROUP BY
							env,
							temporality,
							metric_name,
							reduced_fingerprint,
							bucket_unix_milli`,
	}
}

func condensingSum60sCumulativeView(withMeterFingerprint bool) CreateRefreshableMaterializedViewOperation {
	return CreateRefreshableMaterializedViewOperation{
		Database:     "signoz_metrics",
		ViewName:     condensingViewName("samples_v4_reduced_sum_60s_cumulative", withMeterFingerprint),
		DestTable:    "samples_v4_reduced_sum_60s",
		RefreshEvery: "1 MINUTE",
		RandomizeFor: "10 SECOND",
		Append:       true,
		Empty:        true,
		Columns: withMeterFingerprintColumn(withMeterFingerprint, []Column{
			{Name: "env", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "temporality", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "metric_name", Type: LowCardinalityColumnType{ColumnTypeString}},
			{Name: "reduced_fingerprint", Type: ColumnTypeUInt64},
			{Name: "unix_milli", Type: ColumnTypeInt64},
			{Name: "sum", Type: ColumnTypeFloat64},
			{Name: "count_series", Type: ColumnTypeUInt64},
			{Name: "count_samples", Type: ColumnTypeUInt64},
			{Name: "computed_at", Type: DateTimeColumnType{}},
		}),
		// cumulative counters reduced to per-bucket increments with per-point
		// reset detection (a value drop counts the post-reset value as the
		// increment). the scan reaches one minute further back to supply the
		// previous point at the window edge; a series' first point yields no
		// increment (Prometheus increase() semantics). the output is labeled
		// Delta temporality because the reduced per-bucket values are deltas
		// (the reduced series catalog MV relabels these series to match).
		Query: `SELECT
							env,
							'Delta' AS temporality,
							metric_name,
							reduced_fingerprint,
							bucket_unix_milli AS unix_milli,
							sum(series_increment) AS sum,
							count() AS count_series,
							sum(num_values) AS count_samples,
` +
			ifMeterFingerprint(withMeterFingerprint, "\t\t\t\t\t\t\tany(__meter_fingerprint) AS __meter_fingerprint,\n") +
			`							now() AS computed_at
						FROM
						(
							SELECT
								env,
								temporality,
								metric_name,
								reduced_fingerprint,
								fingerprint,
								bucket_unix_milli,
								sum(increment) AS series_increment,
								count() AS num_values` +
			ifMeterFingerprint(withMeterFingerprint, ",\n\t\t\t\t\t\t\t\tany(__meter_fingerprint) AS __meter_fingerprint") +
			`
							FROM
							(
								SELECT
									env,
									temporality,
									metric_name,
									reduced_fingerprint,
									fingerprint,
									intDiv(unix_milli, 60000) * 60000 AS bucket_unix_milli,
									multiIf(
										row_number() OVER rate_window = 1, nan,
										value < lagInFrame(value, 1) OVER rate_window, value,
										value - lagInFrame(value, 1) OVER rate_window
									) AS increment` +
			ifMeterFingerprint(withMeterFingerprint, ",\n\t\t\t\t\t\t\t\t\t__meter_fingerprint") +
			`
								FROM signoz_metrics.samples_v4_buffer
								PREWHERE reduced_fingerprint != 0
								WHERE (bitAnd(flags, 1) = 0)
									AND ((temporality = 'Cumulative') AND (is_monotonic = true))
									AND (unix_milli < (toUnixTimestamp(now() - toIntervalSecond(120)) * 1000))
									AND (unix_milli >= (toUnixTimestamp(now() - toIntervalMinute(11)) * 1000))
								WINDOW rate_window AS (PARTITION BY env, temporality, metric_name, fingerprint ORDER BY unix_milli)
							)
							WHERE (isNaN(increment) = 0)
								AND (bucket_unix_milli >= (toUnixTimestamp(now() - toIntervalMinute(10)) * 1000))
							GROUP BY
								env,
								temporality,
								metric_name,
								reduced_fingerprint,
								fingerprint,
								bucket_unix_milli
						)
						GROUP BY
							env,
							temporality,
							metric_name,
							reduced_fingerprint,
							bucket_unix_milli`,
	}
}
