package discordwebhook

import "errors"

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
	v := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= int(c - '0')
		case c >= 'a' && c <= 'f':
			v |= int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v |= int(c-'A') + 10
		default:
			return 0, errInvalidHex
		}
	}
	return v, nil
}
