package prepared

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenBuildsOnce(t *testing.T) {
	path := Path(t.TempDir(), "p", "k")
	var builds, reused atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			d, err := Open(t.Context(), path, nil, func() error {
				builds.Add(1)
				time.Sleep(50 * time.Millisecond)
				return os.WriteFile(filepath.Join(path, "made"), nil, 0o644)
			})
			if err != nil {
				t.Error(err)
				return
			}
			if d.Reused {
				reused.Add(1)
			}
			if _, err := os.Stat(filepath.Join(d.Path, "made")); err != nil {
				t.Error(err)
			}
			_ = d.Close()
		})
	}
	wg.Wait()
	if builds.Load() != 1 || reused.Load() != 7 {
		t.Errorf("builds %d, reused %d", builds.Load(), reused.Load())
	}
}

func TestAFailedOrKilledBuildIsMadeAgain(t *testing.T) {
	path := Path(t.TempDir(), "p", "k")
	left := func() error { return os.WriteFile(filepath.Join(path, "left"), nil, 0o644) }
	if _, err := Open(t.Context(), path, nil, func() error { return errors.Join(left(), errors.New("no network")) }); err == nil {
		t.Fatal("a failed build was opened")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("a failed build left its directory")
	}
	// Killed: a directory without the mark that it is complete.
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = left()
	d, err := Open(t.Context(), path, nil, func() error { return nil })
	if err != nil || d.Reused {
		t.Fatalf("Open = %+v, %v", d, err)
	}
	if _, err := os.Stat(filepath.Join(path, "left")); err == nil {
		t.Error("what a killed build left was kept")
	}
	_ = d.Close()
}

func TestWaitingEndsWithTheContext(t *testing.T) {
	path := Path(t.TempDir(), "p", "k")
	building, finish := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		d, err := Open(context.Background(), path, nil, func() error { close(building); <-finish; return nil })
		if err != nil {
			t.Error(err)
			return
		}
		_ = d.Close()
	}()
	<-building
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := Open(ctx, path, cancel, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("Open = %v", err)
	}
	close(finish)
	<-done
}

func TestPurgeKeepsWhatIsUsed(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-10 * 24 * time.Hour)
	open := func(project, key string) *Dir {
		d, err := Open(t.Context(), Path(root, project, key), nil, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	age := func(d *Dir) {
		if err := os.Chtimes(d.Path+lockExt, old, old); err != nil {
			t.Fatal(err)
		}
	}
	unused, recent, inUse := open("a", "unused"), open("a", "recent"), open("b", "in-use")
	_ = unused.Close()
	_ = recent.Close()
	age(unused)
	age(inUse)
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	if n, err := Purge(t.Context(), root, cutoff); err != nil || n != 1 {
		t.Errorf("Purge = %d, %v", n, err)
	}
	for d, want := range map[*Dir]bool{unused: false, recent: true, inUse: true} {
		if _, err := os.Stat(d.Path); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", d.Path, err == nil, want)
		}
	}
	// Its use counts to its end.
	_ = inUse.Close()
	if n, _ := Purge(t.Context(), root, cutoff); n != 0 {
		t.Error("removed a directory whose use just ended")
	}
	again := open("a", "unused")
	if again.Reused {
		t.Error("a removed directory was reused")
	}
	_ = again.Close()
	if n, err := Purge(t.Context(), filepath.Join(root, "none"), cutoff); n != 0 || err != nil {
		t.Errorf("no root = %d, %v", n, err)
	}
}

// A process that dies holding a lock does not block the next one.
func TestTheLockOfADeadProcessIsFree(t *testing.T) {
	if path := os.Getenv("PREPARED_TEST_PATH"); path != "" {
		_, _ = Open(context.Background(), path, nil, func() error {
			_ = os.WriteFile(path+".building", nil, 0o644)
			select {}
		})
	}
	path := Path(t.TempDir(), "p", "k")
	cmd := exec.Command(os.Args[0], "-test.run", t.Name())
	cmd.Env = append(os.Environ(), "PREPARED_TEST_PATH="+path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if _, err := os.Stat(path + ".building"); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	d, err := Open(ctx, path, nil, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
}
