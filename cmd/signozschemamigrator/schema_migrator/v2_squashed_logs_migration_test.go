package schemamigrator

import (
	"testing"
)

func TestCustomRetentionLogsMigrations(t *testing.T) {
	manager := newTestMigrationManager(t)
	checkSchemaMigratorMigrationRecords(t, manager, CustomRetentionLogsMigrations)
}

func TestCustomRetentionLogsMigrationsExactNature(t *testing.T) {
	manager := newTestMigrationManager(t)
	checkSchemaMigrationRecordExactNature(
		t,
		manager,
		CustomRetentionLogsMigrations,
		[]SchemaMigrationRecord{},
	)
}

func TestCustomRetentionLogsMigrationsGuardZeroDayTTL(t *testing.T) {
	want := map[string]string{
		"logs_v2":          "toDateTime(timestamp / 1000000000) + toIntervalDay(if(_retention_days = 0, 30, _retention_days))",
		"logs_v2_resource": "toDateTime(seen_at_ts_bucket_start) + toIntervalDay(if(_retention_days = 0, 30, _retention_days)) + toIntervalSecond(1800)",
	}

	for _, migration := range CustomRetentionLogsMigrations {
		for _, operation := range migration.UpItems {
			create, ok := operation.(CreateTableOperation)
			if !ok {
				continue
			}
			if ttl, ok := want[create.Table]; ok {
				var got string
				switch engine := create.Engine.(type) {
				case MergeTree:
					got = engine.TTL
				case ReplacingMergeTree:
					got = engine.TTL
				default:
					t.Fatalf("%s uses unexpected engine %T", create.Table, create.Engine)
				}
				if got != ttl {
					t.Fatalf("%s TTL = %q, want %q", create.Table, got, ttl)
				}
				delete(want, create.Table)
			}
		}
	}
	for table := range want {
		t.Errorf("migration does not create %s", table)
	}
}

func TestCustomRetentionLogsMigrationsUpgradeGuardsExistingTTL(t *testing.T) {
	var upgrade *SchemaMigrationRecord
	for i := range CustomRetentionLogsMigrations {
		if CustomRetentionLogsMigrations[i].MigrationID == 10 {
			upgrade = &CustomRetentionLogsMigrations[i]
			break
		}
	}
	if upgrade == nil {
		t.Fatal("custom retention logs migrations must include a forward migration for existing installations")
	}

	wantTables := map[string]bool{"logs_v2": false, "logs_v2_resource": false}
	for _, operation := range upgrade.UpItems {
		guard, ok := operation.(GuardZeroDayRetentionTTLOperation)
		if !ok {
			t.Fatalf("unexpected upgrade operation %T", operation)
		}
		wantTables[guard.Table] = true
	}
	for table, found := range wantTables {
		if !found {
			t.Errorf("upgrade migration does not guard %s", table)
		}
	}
}

func TestTableTTLFromEngineFull(t *testing.T) {
	engineFull := "MergeTree PARTITION BY (toDate(timestamp / 1000000000), _retention_days) ORDER BY (timestamp) TTL toDateTime(timestamp / 1000000000) + toIntervalDay(_retention_days) SETTINGS ttl_only_drop_parts = 1"
	got, ok := tableTTLFromEngineFull(engineFull)
	if !ok {
		t.Fatal("expected a TTL expression")
	}
	want := "toDateTime(timestamp / 1000000000) + toIntervalDay(_retention_days)"
	if got != want {
		t.Fatalf("TTL = %q, want %q", got, want)
	}

	if _, ok := tableTTLFromEngineFull("MergeTree ORDER BY (timestamp)"); ok {
		t.Fatal("table without TTL must not return one")
	}
}

func TestGuardRetentionDeleteExpressionPreservesColdStorage(t *testing.T) {
	ttl := "toDateTime(timestamp / 1000000000) + toIntervalDay(_retention_days) DELETE, toDateTime(timestamp / 1000000000) + toIntervalDay(_retention_days_cold) TO VOLUME 'custom-s3'"
	got := guardRetentionDeleteExpression(ttl)
	want := "toDateTime(timestamp / 1000000000) + toIntervalDay(if(_retention_days = 0, 30, _retention_days)) DELETE, toDateTime(timestamp / 1000000000) + toIntervalDay(_retention_days_cold) TO VOLUME 'custom-s3'"
	if got != want {
		t.Fatalf("guarded TTL = %q, want %q", got, want)
	}

	alreadyGuarded := want
	if got := guardRetentionDeleteExpression(alreadyGuarded); got != alreadyGuarded {
		t.Fatalf("already guarded TTL should stay unchanged, got %q", got)
	}
}

func TestGuardZeroDayRetentionTTLOperationFallback(t *testing.T) {
	operation := GuardZeroDayRetentionTTLOperation{
		Database:            "signoz_logs",
		Table:               "logs_v2",
		TimestampExpression: "toDateTime(timestamp / 1000000000)",
	}.OnCluster("cluster")

	got := operation.ToSQL()
	want := "ALTER TABLE signoz_logs.logs_v2 ON CLUSTER cluster MODIFY TTL toDateTime(timestamp / 1000000000) + toIntervalDay(if(_retention_days = 0, 30, _retention_days)) DELETE SETTINGS materialize_ttl_after_modify = 0"
	if got != want {
		t.Fatalf("SQL = %q, want %q", got, want)
	}
}
