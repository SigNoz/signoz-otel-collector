package signozclickhouselogpatternexporter

import (
	"bytes"
	"context"
	"fmt"
	"text/template"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/SigNoz/signoz-otel-collector/exporter/signozclickhouselogpatternexporter/internal/sqltemplates"
)

type mappingRow struct {
	bucket      uint64
	patternID   uint64
	fingerprint string
	ts          uint64
	logID       string
}

type templateRow struct {
	bucket   uint64
	id       uint64
	template string
}

type evolutionRow struct {
	from uint64
	to   uint64
	ts   uint64
}

type store interface {
	insertMappings(ctx context.Context, rows []mappingRow) error
	insertTemplates(ctx context.Context, rows []templateRow) error
	insertEvolutions(ctx context.Context, rows []evolutionRow) error
	close() error
}

const (
	databaseName               = "signoz_logs"
	distributedMappingsTable   = "distributed_log_pattern_mappings"
	distributedTemplatesTable  = "distributed_log_pattern_templates"
	distributedEvolutionsTable = "distributed_log_pattern_evolutions"
)

type clickhouseStore struct {
	conn                driver.Conn
	insertMappingsSQL   string
	insertTemplatesSQL  string
	insertEvolutionsSQL string
}

// newClickhouseStore sends inserts without settings of their own: async
// inserts and the like are set as query parameters of the DSN.
func newClickhouseStore(dsn string) (*clickhouseStore, error) {
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}

	s := &clickhouseStore{}

	for _, q := range []struct {
		dest  *string
		tmpl  *template.Template
		table string
	}{
		{&s.insertMappingsSQL, sqltemplates.MappingsInsertTmpl, distributedMappingsTable},
		{&s.insertTemplatesSQL, sqltemplates.TemplatesInsertTmpl, distributedTemplatesTable},
		{&s.insertEvolutionsSQL, sqltemplates.EvolutionsInsertTmpl, distributedEvolutionsTable},
	} {
		var buf bytes.Buffer
		if err := q.tmpl.Execute(&buf, sqltemplates.InsertData{Database: databaseName, TableName: q.table}); err != nil {
			return nil, fmt.Errorf("execute %s insert template: %w", q.table, err)
		}

		*q.dest = buf.String()
	}

	s.conn, err = clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("open clickhouse: %w", err)
	}

	return s, nil
}

func (s *clickhouseStore) insertMappings(ctx context.Context, rows []mappingRow) error {
	return s.insert(ctx, s.insertMappingsSQL, distributedMappingsTable, len(rows), func(b driver.Batch, i int) error {
		r := rows[i]

		return b.Append(r.bucket, r.patternID, r.fingerprint, r.ts, r.logID)
	})
}

func (s *clickhouseStore) insertTemplates(ctx context.Context, rows []templateRow) error {
	return s.insert(ctx, s.insertTemplatesSQL, distributedTemplatesTable, len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].bucket, rows[i].id, rows[i].template)
	})
}

func (s *clickhouseStore) insertEvolutions(ctx context.Context, rows []evolutionRow) error {
	return s.insert(ctx, s.insertEvolutionsSQL, distributedEvolutionsTable, len(rows), func(b driver.Batch, i int) error {
		return b.Append(rows[i].from, rows[i].to, rows[i].ts)
	})
}

func (s *clickhouseStore) insert(ctx context.Context, query, table string, n int, appendRow func(driver.Batch, int) error) error {
	if n == 0 {
		return nil
	}

	batch, err := s.conn.PrepareBatch(ctx, query)
	if err != nil {
		return fmt.Errorf("prepare insert into %s: %w", table, err)
	}

	for i := 0; i < n; i++ {
		if err := appendRow(batch, i); err != nil {
			_ = batch.Abort()

			return fmt.Errorf("append to %s: %w", table, err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("insert into %s: %w", table, err)
	}

	return nil
}

func (s *clickhouseStore) close() error {
	return s.conn.Close()
}
