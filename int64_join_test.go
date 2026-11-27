package googlesqlite_test

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/googlesqlite/internal"
)

func openInt64JoinFixture(t *testing.T, dsn string) *sql.Conn {
	t.Helper()
	db, err := sql.Open("googlesqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })

	for _, statement := range []string{
		"CREATE TABLE join_lhs (id INT64, k INT64, bucket INT64, label STRING)",
		"CREATE TABLE join_rhs (id INT64, k INT64, bucket INT64, label STRING, float_k FLOAT64)",
		"INSERT INTO join_lhs VALUES (1,9007199254740992,7,'same'), (2,9007199254740993,7,'Same'), (3,NULL,7,NULL), (4,9,7,'other')",
		"INSERT INTO join_rhs VALUES (11,9007199254740992,7,'same',9007199254740992.0), (12,9007199254740992,7,'same',NULL), (13,9007199254740992,8,'same',NULL), (14,9007199254740993,7,'Same',NULL), (15,NULL,7,NULL,NULL), (16,NULL,7,'same',NULL)",
	} {
		if _, err := conn.ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return conn
}

const int64JoinCompound = "r.k = l.k AND l.bucket = r.bucket AND r.id > 11"

func TestInt64ColumnJoinResults(t *testing.T) {
	t.Parallel()
	conn := openInt64JoinFixture(t, ":memory:")
	for _, tc := range []struct {
		name string
		join string
		on   string
		want [][2]int64
	}{
		{"inner", "INNER JOIN", "l.k = r.k", [][2]int64{{1, 11}, {1, 12}, {1, 13}, {2, 14}}},
		{"left", "LEFT JOIN", "r.k = l.k", [][2]int64{{1, 11}, {1, 12}, {1, 13}, {2, 14}, {3, -1}, {4, -1}}},
		{"compound", "LEFT JOIN", int64JoinCompound, [][2]int64{{1, 12}, {2, 14}, {3, -1}, {4, -1}}},
		{"mixed", "INNER JOIN", "l.k = r.float_k", [][2]int64{{1, 11}, {2, 11}}},
		{"string", "INNER JOIN", "l.label = r.label", [][2]int64{{1, 11}, {1, 12}, {1, 13}, {1, 16}, {2, 14}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := "SELECT l.id, COALESCE(r.id, -1) FROM join_lhs AS l " + tc.join +
				" join_rhs AS r ON " + tc.on + " ORDER BY 1, 2"
			rows, err := conn.QueryContext(t.Context(), query)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var got [][2]int64
			for rows.Next() {
				var pair [2]int64
				if err := rows.Scan(&pair[0], &pair[1]); err != nil {
					t.Fatal(err)
				}
				got = append(got, pair)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("rows = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInt64ColumnJoinPlan(t *testing.T) {
	conn, sqliteDB := openInt64JoinPlanFixture(t)
	_, plan := explainInt64Query(t, conn, sqliteDB,
		"SELECT l.id, r.id FROM join_lhs AS l LEFT JOIN join_rhs AS r ON "+int64JoinCompound)
	for line := range strings.SplitSeq(plan, "\n") {
		if strings.Contains(line, "SEARCH join_rhs") && strings.Contains(line, "INDEX") &&
			strings.Contains(line, "k=?") && strings.Contains(line, "bucket=?") {
			t.Log(line)
			return
		}
	}
	t.Fatalf("expected an indexed lookup on both right-hand join keys:\n%s", plan)
}

const int64CorrelatedPredicate = "r.k = l.k AND r.label = 'same'"

func TestInt64CorrelatedFilterResults(t *testing.T) {
	t.Parallel()
	conn := openInt64JoinFixture(t, ":memory:")
	for _, tc := range []struct {
		name string
		op   string
		want []int64
	}{
		{"exists", "EXISTS", []int64{1}},
		{"not_exists", "NOT EXISTS", []int64{2, 3, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := "SELECT l.id FROM join_lhs AS l WHERE " + tc.op +
				" (SELECT 1 FROM join_rhs AS r WHERE " + int64CorrelatedPredicate + ") ORDER BY l.id"
			rows, err := conn.QueryContext(t.Context(), query)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var got []int64
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					t.Fatal(err)
				}
				got = append(got, id)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("rows = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInt64CorrelatedFilterPlan(t *testing.T) {
	conn, sqliteDB := openInt64JoinPlanFixture(t)
	// GoogleSQL DDL does not expose SQLite indexes. Create the fixture index
	// on the same file through the underlying driver.
	if _, err := sqliteDB.ExecContext(t.Context(), "CREATE INDEX join_rhs_k ON join_rhs(k)"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name           string
		query          string
		wantSQL        string
		wantPlanDetail string
	}{
		{
			name:           "correlated conjunction",
			query:          "SELECT l.id FROM join_lhs AS l WHERE EXISTS (SELECT 1 FROM join_rhs AS r WHERE " + int64CorrelatedPredicate + ")",
			wantSQL:        " AND ",
			wantPlanDetail: "SEARCH join_rhs USING INDEX join_rhs_k (k=?)",
		},
		{
			name:           "local equality",
			query:          "SELECT r.id FROM join_rhs AS r WHERE r.k = r.bucket",
			wantSQL:        "googlesqlite_equal(",
			wantPlanDetail: "SCAN join_rhs",
		},
		{
			name:           "uncorrelated subquery",
			query:          "SELECT l.id FROM join_lhs AS l WHERE EXISTS (SELECT 1 FROM join_rhs AS r WHERE r.k = r.bucket)",
			wantSQL:        "googlesqlite_equal(",
			wantPlanDetail: "SCAN join_rhs",
		},
		{
			name:           "correlated disjunction",
			query:          "SELECT l.id FROM join_lhs AS l WHERE EXISTS (SELECT 1 FROM join_rhs AS r WHERE r.k = l.k OR r.label = 'same')",
			wantSQL:        "googlesqlite_or(googlesqlite_equal(",
			wantPlanDetail: "SCAN join_rhs",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query, plan := explainInt64Query(t, conn, sqliteDB, tc.query)
			if !strings.Contains(query, tc.wantSQL) {
				t.Errorf("translated SQL = %s, want %q", query, tc.wantSQL)
			}
			if !strings.Contains(plan, tc.wantPlanDetail) {
				t.Fatalf("plan = %s, want %q", plan, tc.wantPlanDetail)
			}
			t.Log(plan)
		})
	}
}

func openInt64JoinPlanFixture(t *testing.T) (*sql.Conn, *sql.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "joins.db")
	conn := openInt64JoinFixture(t, dsn)
	sqliteDB, err := sql.Open("googlesqlite_sqlite3", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqliteDB.Close() })
	return conn, sqliteDB
}

func explainInt64Query(t *testing.T, conn *sql.Conn, sqliteDB *sql.DB, query string) (string, string) {
	t.Helper()
	ctx, collector := internal.NewSQLCollectorContext(t.Context())
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	queries := collector.Queries()
	if len(queries) != 1 {
		t.Fatalf("expected one translated query, got %v", queries)
	}
	planRows, err := sqliteDB.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+queries[0])
	if err != nil {
		t.Fatal(err)
	}
	defer planRows.Close()
	var details []string
	for planRows.Next() {
		var id, parent, unused int
		var detail string
		if err := planRows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	if err := planRows.Err(); err != nil {
		t.Fatal(err)
	}
	return queries[0], strings.Join(details, "\n")
}
