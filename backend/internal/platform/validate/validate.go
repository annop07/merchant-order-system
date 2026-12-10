// Package validate holds small input checks shared by every module, so the
// same rules (and the same bugs fixes) apply everywhere.
package validate

import (
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// UUID parses any spelling uuid.Parse accepts (upper case, {braces},
// urn:uuid:…, no hyphens) and returns the canonical lower-case hyphenated
// form. Always store and compare the canonical form: two spellings of one ID
// must never be treated as two different IDs (line merging, lock ordering and
// request hashing all depend on it).
func UUID(s string) (string, bool) {
	u, err := uuid.Parse(s)
	if err != nil {
		return "", false
	}
	return u.String(), true
}

// Text reports whether s can be stored in a PostgreSQL text column:
// valid UTF-8 and no NUL bytes (Postgres rejects both with an error).
func Text(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// Len counts characters, not bytes, matching PostgreSQL's length(). A Thai
// character is 3 bytes in UTF-8, so byte counts would cut Thai text short.
func Len(s string) int {
	return utf8.RuneCountInString(s)
}

// TextBetween reports whether s is storable text with min..max characters.
func TextBetween(s string, min, max int) bool {
	n := Len(s)
	return Text(s) && n >= min && n <= max
}
