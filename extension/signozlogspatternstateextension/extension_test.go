package signozlogspatternstateextension

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	cmock "github.com/SigNoz/clickhouse-go-mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLatestState(t *testing.T) {
	newest := `SELECT instance_id, timestamp FROM signoz_logs\.distributed_log_pattern_snapshots WHERE timestamp >= \? ORDER BY timestamp DESC LIMIT 1`
	body := `SELECT state FROM signoz_logs\.distributed_log_pattern_snapshots WHERE instance_id = \? AND timestamp = \? LIMIT 1`
	newestCols := []cmock.ColumnType{{Name: "instance_id", Type: "String"}, {Name: "timestamp", Type: "UInt64"}}
	stateCols := []cmock.ColumnType{{Name: "state", Type: "String"}}
	testCases := []struct {
		name      string
		expect    func(conn cmock.ClickConnMockCommon)
		wantState []byte
		wantErr   bool
	}{
		{
			name: "SnapshotInLookback_ItsState",
			expect: func(conn cmock.ClickConnMockCommon) {
				conn.ExpectQueryRow(newest).WillReturnRow(cmock.NewRow(newestCols, []any{"collector-2", uint64(1797660000000000000)}))
				conn.ExpectQueryRow(body).WillReturnRow(cmock.NewRow(stateCols, []any{`{"version":1}`}))
			},
			wantState: []byte(`{"version":1}`),
		},
		{
			name: "NoSnapshot_NilState",
			expect: func(conn cmock.ClickConnMockCommon) {
				conn.ExpectQueryRow(newest).WillReturnRow(cmock.NewRow(newestCols, nil))
			},
		},
		{
			name: "QueryFails_Error",
			expect: func(conn cmock.ClickConnMockCommon) {
				conn.ExpectQueryRow(newest).WillReturnRow(cmock.NewRow(newestCols, nil)).WillReturnError(errors.New("connection refused"))
			},
			wantErr: true,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			conn, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
			require.NoError(t, err)
			testCase.expect(conn)
			e := &stateExtension{cfg: createDefaultConfig().(*Config), conn: conn}

			state, err := e.LatestState(context.Background())

			if testCase.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, testCase.wantState, state)
			assert.NoError(t, conn.ExpectationsWereMet())
		})
	}
}

func TestSaveState(t *testing.T) {
	insert := `INSERT INTO signoz_logs\.distributed_log_pattern_snapshots \(instance_id, timestamp, state\)`
	testCases := []struct {
		name    string
		expect  func(conn cmock.ClickConnMockCommon)
		wantErr bool
	}{
		{
			name: "Saved_OneRowSent",
			expect: func(conn cmock.ClickConnMockCommon) {
				b := conn.ExpectPrepareBatch(insert)
				b.ExpectAppend()
				b.ExpectSend()
			},
		},
		{
			name: "PrepareFails_Error",
			expect: func(conn cmock.ClickConnMockCommon) {
				conn.ExpectPrepareBatch(insert).WillReturnError(errors.New("connection refused"))
			},
			wantErr: true,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			conn, err := cmock.NewClickHouseWithQueryMatcher(nil, sqlmock.QueryMatcherRegexp)
			require.NoError(t, err)
			testCase.expect(conn)
			e := &stateExtension{cfg: createDefaultConfig().(*Config), conn: conn}

			err = e.SaveState(context.Background(), "collector-4", []byte(`{"version":1}`))

			if testCase.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.NoError(t, conn.ExpectationsWereMet())
		})
	}
}
