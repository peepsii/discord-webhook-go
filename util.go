package discordwebhook

import (
	"errors"
	"strconv"
	"time"
)

// timeNowFunc returns the current time. It is stored as a variable so it can
// be replaced in tests for deterministic timestamp behavior.
var timeNowFunc = time.Now

// errInvalidHex is returned when a hex color string is not a valid 6-digit
// hexadecimal value (with or without a leading '#').
var errInvalidHex = errors.New("invalid hex color string")

// parseHexColor converts a hexadecimal color string (e.g. "#FF5733" or "FF5733")
// to its integer representation. It returns an error if the string is not a
// valid 6-digit hex value.
func parseHexColor(s string) (int, error) {
	if len(s) > 0 && s[0] == '#' {
		s = s[1:]
	}
	if len(s) != 6 {
		return 0, errInvalidHex
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, errInvalidHex
	}
	return int(v), nil
}
