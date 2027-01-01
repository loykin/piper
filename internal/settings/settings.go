// Package settings is what an installation says about itself, to read: sections
// of named values. It knows no module and no page, so a new value needs no
// change on the way from the part that has it to the page that shows it.
package settings

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Sections that more than one part fills. A section is its title.
const (
	ArtifactStore = "Artifact Store"
	Metrics       = "Metrics"
	Database      = "Database"
	OldData       = "Old Data"
)

// Health states.
const (
	Healthy     = "healthy"
	Degraded    = "degraded"
	Unreachable = "unreachable"
)

// Sheet is all of one installation's plane.
type Sheet struct {
	Sections []Section `json:"sections"`
}

type Section struct {
	Title string `json:"title"`
	// Health is for what can fail while the server runs.
	Health *Health `json:"health,omitempty"`
	Items  []Item  `json:"items"`
}

// Health is the state of a section. Whoever fills Message removes secrets.
type Health struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

type Item struct {
	// Key is the config key to change; empty for a fact, such as a size.
	Key   string `json:"key,omitempty"`
	Label string `json:"label"`
	Value value  `json:"value"`
	// Default: nobody set it.
	Default bool `json:"default"`
	// Always: worth seeing also as a default, such as when data is deleted.
	Always bool `json:"always,omitempty"`
}

// value has a type of its own, so that only the constructors here make one from
// what the program holds, and a secret does not come in by assignment.
type value string

const (
	none = "—"
	// Never is a period that is off.
	Never = "Never"
)

func text(s string) value {
	if s == "" {
		return none
	}
	return value(s)
}

// Text is for what cannot hold a secret.
func Text(label, s string) Item { return Item{Label: label, Value: text(s)} }

func Number(label string, n int64) Item { return Text(label, strconv.FormatInt(n, 10)) }

func Flag(label string, on bool) Item {
	if on {
		return Text(label, "Yes")
	}
	return Text(label, "No")
}

func List(label string, all []string) Item { return Text(label, strings.Join(all, ", ")) }

// Secret tells only whether it is set.
func Secret(label string, set bool) Item {
	if set {
		return Text(label, "Set")
	}
	return Text(label, "Not set")
}

// Time is a moment, in UTC.
func Time(label string, t time.Time) Item {
	return Text(label, t.UTC().Format("2006-01-02 15:04 UTC"))
}

// Bytes in the largest unit that leaves a whole part.
func Bytes(label string, n int64) Item {
	size, unit := float64(n), "B"
	for _, next := range []string{"KiB", "MiB", "GiB", "TiB", "PiB"} {
		if size < 1024 {
			break
		}
		size, unit = size/1024, next
	}
	digits := 1
	if unit == "B" || size == float64(int64(size)) {
		digits = 0
	}
	return Text(label, strconv.FormatFloat(size, 'f', digits, 64)+" "+unit)
}

// Duration in words: "90 days", "1 hour 30 minutes".
func Duration(label string, d time.Duration) Item {
	if d < time.Second {
		return Text(label, d.String())
	}
	var parts []string
	for _, unit := range []struct {
		name string
		of   time.Duration
	}{{"day", 24 * time.Hour}, {"hour", time.Hour}, {"minute", time.Minute}, {"second", time.Second}} {
		n := d / unit.of
		d -= n * unit.of
		switch {
		case n == 1:
			parts = append(parts, "1 "+unit.name)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %ss", n, unit.name))
		}
	}
	return Text(label, strings.Join(parts, " "))
}

// Period is a duration after which something is deleted; 0 is never.
func Period(label string, d time.Duration) Item {
	if d <= 0 {
		return Text(label, Never)
	}
	return Duration(label, d)
}

// harmless are the parameters of an address that are shown.
var harmless = map[string]bool{"region": true, "endpoint": true, "s3ForcePathStyle": true}

// Address is a URL without its password, and without every parameter that is not
// known to be harmless.
func Address(label, raw string) Item { return Text(label, PublicAddress(raw)) }

// PublicAddress is raw as Address shows it.
func PublicAddress(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "Not a valid address"
	}
	if u.User != nil {
		u.User = url.User(u.User.Username())
	}
	q := u.Query()
	for name, values := range q {
		if !harmless[name] {
			q[name] = []string{"hidden"}
			continue
		}
		for i, v := range values {
			// The endpoint is an address itself.
			if inner, err := url.Parse(v); err != nil || inner.User != nil {
				values[i] = PublicAddress(v)
			}
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Add puts items at the end of the section with this title, which it makes when
// there is none, and returns it.
func (s *Sheet) Add(title string, items ...Item) *Section {
	for i := range s.Sections {
		if s.Sections[i].Title == title {
			s.Sections[i].Items = append(s.Sections[i].Items, items...)
			return &s.Sections[i]
		}
	}
	s.Sections = append(s.Sections, Section{Title: title, Items: append([]Item{}, items...)})
	return &s.Sections[len(s.Sections)-1]
}

// Clone is a sheet that can be added to without a change of s.
func (s Sheet) Clone() Sheet {
	out := Sheet{Sections: make([]Section, 0, len(s.Sections))}
	for _, section := range s.Sections {
		section.Items = append([]Item{}, section.Items...)
		out.Sections = append(out.Sections, section)
	}
	return out
}
