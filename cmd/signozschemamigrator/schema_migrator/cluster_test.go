package schemamigrator

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestQuoteClusterName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "plain identifier", in: "cluster", want: "cluster"},
		{name: "underscore and digits", in: "signoz_cluster_1", want: "signoz_cluster_1"},
		{name: "hyphenated", in: "dev-signoz", want: "`dev-signoz`"},
		{name: "leading digit", in: "1cluster", want: "`1cluster`"},
		{name: "already quoted", in: "`dev-signoz`", want: "`dev-signoz`"},
		{name: "embedded backtick", in: "a`b-c", want: "`a``b-c`"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, quoteClusterName(tc.in))
		})
	}
}

func TestOnClusterQuotesHyphenatedNames(t *testing.T) {
	addCol := AlterTableAddColumn{
		Database: "db",
		Table:    "tbl",
		Column:   Column{Name: "col", Type: ColumnTypeString},
	}
	assert.Contains(t, addCol.OnCluster("dev-signoz").ToSQL(), "ON CLUSTER `dev-signoz`")

	dropIdx := AlterTableDropIndex{
		Database: "db",
		Table:    "tbl",
		Index:    Index{Name: "idx"},
	}
	assert.Contains(t, dropIdx.OnCluster("dev-signoz").ToSQL(), "ON CLUSTER `dev-signoz`")

	dropProj := DropProjectionOperation{
		Database:   "db",
		Table:      "tbl",
		Projection: Projection{Name: "proj"},
	}
	assert.Contains(t, dropProj.OnCluster("dev-signoz").ToSQL(), "ON CLUSTER `dev-signoz`")

	createTbl := CreateTableOperation{
		Database: "db",
		Table:    "tbl",
		Columns:  []Column{{Name: "id", Type: ColumnTypeInt16}},
		Engine:   Distributed{Cluster: "dev-signoz", Database: "db", Table: "local_tbl", ShardingKey: "rand()"},
	}
	sql := createTbl.OnCluster("dev-signoz").ToSQL()
	assert.Contains(t, sql, "ON CLUSTER `dev-signoz`")
	assert.Contains(t, sql, "Distributed('dev-signoz', db, local_tbl, rand())")
}
