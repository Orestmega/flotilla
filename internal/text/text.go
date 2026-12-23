// Package text has helpers for text that people read.
package text

import (
	"regexp"
	"unicode/utf8"
)

// Shorten returns s cut to at most n characters, ending with "..." if
// something is missing. It counts characters and not bytes: half of a
// Cyrillic letter or an emoji would be shown as "�".
func Shorten(s string, n int) string {
	if len(s) <= n || utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:max(n-3, 0)]) + "..."
}

var credentials = regexp.MustCompile(`://[^/\s]+@`)

// HideCredentials replaces what stands before the "@" in URLs: the password
// of a database, or the token of a private Git repository.
func HideCredentials(s string) string {
	return credentials.ReplaceAllString(s, "://***@")
}
