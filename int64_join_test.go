package googlesqlite_test

import (
	"database/sql"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/googlesqlite"
)

func openInt64JoinFixture(t *testing.T) *sql.Conn {
	t.Helper()
	db, err := sql.Open("googlesqlite", ":memory:")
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
		"INSERT INTO join_rhs VALUES (11,9007199254740992,7,'same',9007199254740992.0), (12,9007199254740992,7,'same',NULL), (13,9007199254740992,8,'same',NULL), (14,9007199254740993,7,'Same',NULL), (15,NULL,7,NULL,NULL)",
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
	conn := openInt64JoinFixture(t)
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
		{"string", "INNER JOIN", "l.label = r.label", [][2]int64{{1, 11}, {1, 12}, {1, 13}, {2, 14}}},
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
	const printPlan = "GOOGLESQLITE_TEST_INT64_JOIN_PRINT_PLAN"
	if os.Getenv(printPlan) == "" {
		// The existing explain mode prints its plan to stdout. Capture it
		// without redirecting process-wide stdout in the rest of the suite.
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInt64ColumnJoinPlan$")
		cmd.Env = append(os.Environ(), printPlan+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("explain: %v\n%s", err, out)
		}
		for line := range strings.SplitSeq(string(out), "\n") {
			if strings.Contains(line, "SEARCH join_rhs") && strings.Contains(line, "INDEX") &&
				strings.Contains(line, "k=?") && strings.Contains(line, "bucket=?") {
				t.Log(line)
				return
			}
		}
		t.Fatalf("expected an indexed lookup on both right-hand join keys:\n%s", out)
	}

	conn := openInt64JoinFixture(t)
	withRawConn(t, conn, func(c *googlesqlite.Conn) { c.SetExplainMode(true) })
	rows, err := conn.QueryContext(t.Context(),
		"SELECT l.id, r.id FROM join_lhs AS l LEFT JOIN join_rhs AS r ON "+int64JoinCompound)
	if err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
}
