// Package nameid is the one rule for the id of what has a name and many
// instances: a pipeline's runs, a template's versions. The id is
// "<name>-<yyyymmdd>-<hhmmss>-<8 hex>[-<part>]", in UTC, so it says by itself
// what it is of and when it was made, in a log, a Job or a folder.
package nameid

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// New is the unique part of an id: the UTC time and a random number,
// "20261228-101307-3f9a2c1b".
func New() string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand)
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

// Of is the id of an instance of name: "iris-20261228-101307-3f9a2c1b".
// unique is New(), with "-<part>" after it when one call makes several.
func Of(name, unique string) string {
	return slug(name) + "-" + unique
}

var instance = regexp.MustCompile(`^(.+)-\d{8}-\d{6}-[0-9a-f]{8}(?:-.*)?$`)

// Name is the name part of an id: "iris". An id that is not an instance's is
// all name.
func Name(id string) string {
	if m := instance.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return id
}

// slug keeps letters and digits of any script, lowercase, and puts one '-'
// for what is between them, so the id is one path segment.
func slug(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c)
	})
	if len(words) == 0 {
		return "unnamed"
	}
	return strings.Join(words, "-")
}
