package settings

import (
	"strings"
	"testing"
	"time"
)

func TestValues(t *testing.T) {
	for want, item := range map[string]Item{
		"90 days":           Period("", 90*24*time.Hour),
		"Never":             Period("", 0),
		"1 hour 30 minutes": Duration("", 90*time.Minute),
		"0s":                Duration("", 0),
		"1 day 1 second":    Duration("", 24*time.Hour+time.Second),
		"512 B":             Bytes("", 512),
		"1 GiB":             Bytes("", 1<<30),
		"1.5 KiB":           Bytes("", 1536),
		"a, b":              List("", []string{"a", "b"}),
		"—":                 Text("", ""),
		"Set":               Secret("", true),
	} {
		if string(item.Value) != want {
			t.Errorf("got %q, want %q", item.Value, want)
		}
	}
}

func TestAddressHidesWhatIsNotKnownToBeHarmless(t *testing.T) {
	for _, raw := range []string{
		"s3://bucket?region=eu&endpoint=http%3A%2F%2Fminio%3A9000&accessKey=MARK&secretKey=MARK&sessionToken=MARK&new=MARK",
		"https://user:MARK@host/path?token=MARK",
		"s3://bucket?endpoint=http%3A%2F%2Fu%3AMARK%40minio",
		"clickhouse://u:MARK@h:9000/db?password=MARK",
		"http://[::1?p=MARK",
	} {
		got := PublicAddress(raw)
		if strings.Contains(got, "MARK") {
			t.Errorf("%s: %s", raw, got)
		}
	}
	if got := PublicAddress("s3://bucket?endpoint=http%3A%2F%2Fminio%3A9000&region=eu"); got != "s3://bucket?endpoint=http%3A%2F%2Fminio%3A9000&region=eu" {
		t.Errorf("changed a harmless address: %s", got)
	}
}

func TestAddJoinsASectionAndCloneIsApart(t *testing.T) {
	var s Sheet
	s.Add("A", Text("1", "x"))
	c := s.Clone()
	c.Add("A", Text("2", "y")).Health = &Health{State: Healthy}
	c.Add("B")
	if len(s.Sections) != 1 || len(s.Sections[0].Items) != 1 || s.Sections[0].Health != nil {
		t.Errorf("the original changed: %+v", s)
	}
	if len(c.Sections) != 2 || len(c.Sections[0].Items) != 2 {
		t.Errorf("clone = %+v", c)
	}
}
