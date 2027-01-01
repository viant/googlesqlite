package internal

import (
	"testing"
	"time"

	"github.com/goccy/googlesqlite/internal/functions/date"
	"github.com/goccy/googlesqlite/internal/value"
)

func TestCivilDateFromUnixDays(t *testing.T) {
	for _, tc := range []struct {
		days int64
		want string
	}{
		{-719162, "0001-01-01"},
		{-1, "1969-12-31"},
		{0, "1970-01-01"},
		{20819, "2027-01-01"},
		{2932896, "9999-12-31"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			d, err := date.DATE_FROM_UNIX_DATE(tc.days)
			if err != nil {
				t.Fatal(err)
			}
			i, err := value.DateFromInt64Value(tc.days)
			if err != nil {
				t.Fatal(err)
			}
			for name, got := range map[string]time.Time{
				"literal":  time.Time(dateValueFromLiteral(tc.days)),
				"function": time.Time(d.(value.DateValue)),
				"integer":  i,
			} {
				if got.Location() != time.UTC || got.Format(time.DateTime) != tc.want+" 00:00:00" {
					t.Errorf("%s: got %v, want %s at midnight UTC", name, got, tc.want)
				}
			}
		})
	}
}
