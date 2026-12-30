package execplane

import (
	"os"
	"testing"
	"time"

	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/prepared"
)

// The server removes what no step used for prepared_ttl: 7 days when unset,
// never when 0.
func TestRetentionRemovesUnusedPreparedDirectories(t *testing.T) {
	day := 24 * time.Hour
	for name, tc := range map[string]struct {
		ttl  *time.Duration
		age  time.Duration
		kept bool
	}{
		"default, 6 days": {nil, 6 * day, true},
		"default, 8 days": {nil, 8 * day, false},
		"one day":         {new(day), 2 * day, false},
		"never":           {new(time.Duration(0)), 800 * day, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := newTestPiper(t, Config{OutputDir: dir, Runtime: RuntimeConfig{
				Type: RuntimeBaremetal, Baremetal: BaremetalRuntimeConfig{PreparedTTL: tc.ttl},
			}})
			d, err := prepared.Open(t.Context(), prepared.Path(objectkey.PreparedRoot(dir), "p", "k"), nil, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			_ = d.Close()
			used := time.Now().Add(-tc.age)
			if err := os.Chtimes(d.Path+".lock", used, used); err != nil {
				t.Fatal(err)
			}
			p.retention.Run(t.Context())
			if _, err := os.Stat(d.Path); (err == nil) != tc.kept {
				t.Errorf("kept = %v, want %v", err == nil, tc.kept)
			}
		})
	}
}
