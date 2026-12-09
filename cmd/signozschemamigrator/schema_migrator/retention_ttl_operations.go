package schemamigrator

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/ClickHouse/clickhouse-go/v2"
)

const guardRetentionDaysFallback = 30

var retentionDaysToken = regexp.MustCompile(`toIntervalDay\(\s*_retention_days\s*\)`)

// GuardZeroDayRetentionTTLOperation rewrites a logs table's existing TTL so
// that a zero _retention_days value falls back to a positive retention instead
// of expiring rows on write. Only the DELETE retention expression is wrapped;
// any existing TO VOLUME clause and custom volume name are left untouched.
type GuardZeroDayRetentionTTLOperation struct {
	cluster string

	Database            string
	Table               string
	TimestampExpression string
	AdditionalDelay     string
}

func (o GuardZeroDayRetentionTTLOperation) OnCluster(cluster string) Operation {
	o.cluster = cluster
	return &o
}

func (o GuardZeroDayRetentionTTLOperation) WithReplication() Operation {
	return &o
}

func (o GuardZeroDayRetentionTTLOperation) ShouldWaitForDistributionQueue() (bool, string, string) {
	return false, o.Database, o.Table
}

func (o GuardZeroDayRetentionTTLOperation) IsMutation() bool {
	// MODIFY TTL with materialize_ttl_after_modify=0 only changes table metadata.
	return false
}

func (o GuardZeroDayRetentionTTLOperation) IsIdempotent() bool {
	return true
}

func (o GuardZeroDayRetentionTTLOperation) IsLightweight() bool {
	return true
}

func (o GuardZeroDayRetentionTTLOperation) ForceMigrate() bool {
	return false
}

// ToSQL is a static fallback used when the current TTL cannot be read. The
// migration manager prefers SQL, which preserves existing cold-storage rules.
func (o GuardZeroDayRetentionTTLOperation) ToSQL() string {
	ttl := fmt.Sprintf("%s + toIntervalDay(if(_retention_days = 0, %d, _retention_days))%s DELETE",
		o.TimestampExpression, guardRetentionDaysFallback, o.AdditionalDelay)

	var sql strings.Builder
	sql.WriteString("ALTER TABLE ")
	sql.WriteString(o.Database)
	sql.WriteString(".")
	sql.WriteString(o.Table)
	if o.cluster != "" {
		sql.WriteString(" ON CLUSTER ")
		sql.WriteString(o.cluster)
	}
	sql.WriteString(" MODIFY TTL ")
	sql.WriteString(ttl)
	sql.WriteString(" SETTINGS materialize_ttl_after_modify = 0")
	return sql.String()
}

// SQL returns the guarded TTL statement for the table's current TTL. It is
// called by the migration manager so custom cold-storage volume names and
// TO VOLUME clauses survive the upgrade.
func (o GuardZeroDayRetentionTTLOperation) SQL(ctx context.Context, conn clickhouse.Conn) (string, error) {
	var engineFull string
	query := "SELECT engine_full FROM system.tables WHERE database = ? AND name = ?"
	if err := conn.QueryRow(ctx, query, o.Database, o.Table).Scan(&engineFull); err != nil {
		return "", err
	}

	currentTTL, ok := tableTTLFromEngineFull(engineFull)
	if !ok {
		return "", nil
	}

	guardedTTL := guardRetentionDeleteExpression(currentTTL)
	if guardedTTL == currentTTL {
		return "", nil
	}

	var sql strings.Builder
	sql.WriteString("ALTER TABLE ")
	sql.WriteString(o.Database)
	sql.WriteString(".")
	sql.WriteString(o.Table)
	if o.cluster != "" {
		sql.WriteString(" ON CLUSTER ")
		sql.WriteString(o.cluster)
	}
	sql.WriteString(" MODIFY TTL ")
	sql.WriteString(guardedTTL)
	sql.WriteString(" SETTINGS materialize_ttl_after_modify = 0")
	return sql.String(), nil
}

func tableTTLFromEngineFull(engineFull string) (string, bool) {
	marker := " TTL "
	index := strings.Index(engineFull, marker)
	if index < 0 {
		return "", false
	}

	ttl := engineFull[index+len(marker):]
	if settingsIndex := strings.Index(ttl, " SETTINGS "); settingsIndex >= 0 {
		ttl = ttl[:settingsIndex]
	}
	ttl = strings.TrimSpace(ttl)
	return ttl, ttl != ""
}

func guardRetentionDeleteExpression(ttl string) string {
	return retentionDaysToken.ReplaceAllString(ttl,
		fmt.Sprintf("toIntervalDay(if(_retention_days = 0, %d, _retention_days))", guardRetentionDaysFallback))
}

type dynamicSQLOperation interface {
	Operation
	SQL(context.Context, clickhouse.Conn) (string, error)
}

func operationSQL(ctx context.Context, conn clickhouse.Conn, operation Operation) (string, error) {
	if dynamic, ok := operation.(dynamicSQLOperation); ok {
		return dynamic.SQL(ctx, conn)
	}
	return operation.ToSQL(), nil
}
