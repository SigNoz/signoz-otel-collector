package schemamigrator

import "testing"

func TestLogsMigrations(t *testing.T) {
	manager := newTestMigrationManager(t)
	checkSchemaMigratorMigrationRecords(t, manager, LogsMigrations)
}

func TestLogsMigrationsExactNature(t *testing.T) {
	manager := newTestMigrationManager(t)
	checkSchemaMigrationRecordExactNature(
		t,
		manager,
		[]SchemaMigrationRecord{
			LogsMigrations[1],
			LogsMigrations[2],
			LogsMigrations[4],
			LogsMigrations[5],
			LogsMigrations[6],  // 2001 (sync)
			LogsMigrations[7],  // 2002 (sync)
			LogsMigrations[8],  // 2003 (sync)
			LogsMigrations[9],  // 2004 (sync)
			LogsMigrations[10], // 2005 (sync)
			LogsMigrations[11], // 2006 (sync)
			LogsMigrations[12], // 2007 (sync)
			LogsMigrations[13], // 2008 (sync)
			LogsMigrations[14], // 2009 (sync)
		},
		[]SchemaMigrationRecord{
			LogsMigrations[0], // 1000 (async)
			LogsMigrations[3], // 1003 (async)
		},
	)
}
