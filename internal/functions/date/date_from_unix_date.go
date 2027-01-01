package date

import (
	"github.com/goccy/googlesqlite/internal/functions/helper"
	"github.com/goccy/googlesqlite/internal/value"
)

func DATE_FROM_UNIX_DATE(unixdate int64) (value.Value, error) {
	return value.DateValue(value.DateFromUnixDays(unixdate)), nil
}

var BindDateFromUnixDate = helper.Scalar1(func(a value.Value) (value.Value, error) {
	unixdate, err := a.ToInt64()
	if err != nil {
		return nil, err
	}
	return DATE_FROM_UNIX_DATE(unixdate)
})
