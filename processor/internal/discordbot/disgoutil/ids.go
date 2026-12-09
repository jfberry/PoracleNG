// Package disgoutil holds small conversion helpers between Poracle's
// string-based Discord IDs and disgo's types.
package disgoutil

import (
	"strconv"

	"github.com/disgoorg/snowflake/v2"
)

// ParseID parses a decimal snowflake string. ok is false for anything that is
// not a valid unsigned 64-bit integer.
func ParseID(s string) (snowflake.ID, bool) {
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n == 0 {
		return 0, false
	}
	return snowflake.ID(n), true
}

// IDString renders a snowflake as a decimal string.
func IDString(id snowflake.ID) string {
	return strconv.FormatUint(uint64(id), 10)
}

// IDOrEmpty renders a snowflake as a string, "" for the zero ID (a field the
// payload did not carry).
func IDOrEmpty(id snowflake.ID) string {
	if id == 0 {
		return ""
	}
	return IDString(id)
}
