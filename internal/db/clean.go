package db

import (
	"bytes"
	"strconv"
)

// CleanJSON makes JSON fit to keep: Postgres takes neither a NUL nor half of
// a surrogate pair in jsonb, nor what is no UTF-8. Each escape that writes
// one, and each run of bytes that is no UTF-8, becomes with, which goes into
// a JSON string as it is. The text \u0000, its backslash escaped, writes no
// NUL and stays.
func CleanJSON(raw []byte, with string) []byte {
	raw = bytes.ToValidUTF8(raw, []byte(with))
	var out []byte
	done := 0 // raw[:done] is in out, cleaned
	for i := 0; ; {
		n := bytes.IndexByte(raw[i:], '\\')
		if n < 0 {
			break
		}
		i += n
		u, ok := unicodeEscape(raw[i:])
		if !ok {
			// Any other escape, an escaped backslash among them.
			i = min(i+2, len(raw))
			continue
		}
		low, paired := unicodeEscape(raw[i+6:])
		switch {
		case u >= 0xD800 && u < 0xDC00 && paired && low >= 0xDC00 && low < 0xE000:
			i += 12
		case u == 0, u >= 0xD800 && u < 0xE000:
			out = append(append(out, raw[done:i]...), with...)
			i += 6
			done = i
		default:
			i += 6
		}
	}
	if done == 0 {
		return raw
	}
	return append(out, raw[done:]...)
}

// unicodeEscape reads the \uXXXX that raw starts with.
func unicodeEscape(raw []byte) (uint64, bool) {
	if len(raw) < 6 || raw[0] != '\\' || raw[1] != 'u' {
		return 0, false
	}
	u, err := strconv.ParseUint(string(raw[2:6]), 16, 16)
	return u, err == nil
}
