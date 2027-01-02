package schemamigrator

import (
	"testing"
)

func TestMetadataMigrations(t *testing.T) {
	manager := newTestMigrationManager(t)
	checkSchemaMigratorMigrationRecords(t, manager, MetadataMigrations)
}

func TestMetadataMigrationsExactNature(t *testing.T) {
	manager := newTestMigrationManager(t)
	checkSchemaMigrationRecordExactNature(
		t,
		manager,
		[]SchemaMigrationRecord{
			MetadataMigrations[0],
			MetadataMigrations[1],
			MetadataMigrations[2],
			MetadataMigrations[3],
			MetadataMigrations[4],
			MetadataMigrations[5],
			MetadataMigrations[6], // 1006
		},
		[]SchemaMigrationRecord{
			MetadataMigrations[7], // 1007
		},
	)

}
