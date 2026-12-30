// Package prepared keeps the directories that steps' prepare commands made, so
// that a later step with the same commands and inputs uses one instead of
// making it again. It knows nothing of what is in them.
//
// A directory is <root>/<key>, and <root>/<key>.lock is locked shared while a
// step uses it and exclusively while one makes or removes it. The kernel frees
// the lock of a process that dies. The lock file's time is the last use; the
// file itself stays when the directory is removed, because another process may
// be waiting on it.
package prepared

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/loykin/piper/internal/objectkey"
)

const (
	// readyFile is in a directory whose commands all succeeded.
	readyFile = ".piper-ready"
	lockExt   = ".lock"
	lockPoll  = 200 * time.Millisecond
)

// Dir is a prepared directory in use.
type Dir struct {
	Path   string
	Reused bool // it was there already
	lock   *os.File
}

// Path is the directory of key under a project's root. It never changes, as
// what is in it may hold its own path.
func Path(root, projectID, key string) string {
	return filepath.Join(objectkey.LocalPath(root, objectkey.Project(projectID)), key)
}

// Open returns the directory at path, made by build when it is not there. Of
// several callers at once one builds and the others wait; waiting is called
// once when this one has to. A failed build leaves nothing.
func Open(ctx context.Context, path string, waiting func(), build func() error) (*Dir, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path+lockExt, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	d := &Dir{Path: path, Reused: true, lock: lock}
	for {
		held, err := tryLock(lock, false)
		if err != nil {
			return nil, errors.Join(err, lock.Close())
		}
		if held && isReady(path) {
			d.touch()
			return d, nil
		}
		if held {
			if err := unlock(lock); err != nil {
				return nil, errors.Join(err, lock.Close())
			}
			if held, err = tryLock(lock, true); err != nil {
				return nil, errors.Join(err, lock.Close())
			}
		}
		if held {
			if !isReady(path) {
				if err := create(path, build); err != nil {
					return nil, errors.Join(err, lock.Close())
				}
				d.Reused = false
			}
			d.touch()
			if err := unlock(lock); err != nil {
				return nil, errors.Join(err, lock.Close())
			}
			continue // and use it, shared
		}
		if waiting != nil {
			waiting()
			waiting = nil
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), lock.Close())
		case <-time.After(lockPoll):
		}
	}
}

func isReady(path string) bool {
	_, err := os.Stat(filepath.Join(path, readyFile))
	return err == nil
}

func create(path string, build func() error) error {
	if err := os.RemoveAll(path); err != nil { // a build that was killed
		return fmt.Errorf("clear prepared directory: %w", err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	if err := build(); err != nil {
		_ = os.RemoveAll(path)
		return err
	}
	return os.WriteFile(filepath.Join(path, readyFile), nil, 0o644)
}

func (d *Dir) touch() {
	now := time.Now()
	_ = os.Chtimes(d.lock.Name(), now, now)
}

// Close ends the use, whose time counts from now.
func (d *Dir) Close() error {
	d.touch()
	return d.lock.Close()
}

// Purge removes the directories of every project under root that no step has
// used since cutoff, and returns how many. One in use stays.
func Purge(ctx context.Context, root string, cutoff time.Time) (int64, error) {
	locks, err := filepath.Glob(filepath.Join(objectkey.LocalPath(root, objectkey.Projects()), "*", "*"+lockExt))
	if err != nil {
		return 0, err
	}
	var removed int64
	var errs []error
	for _, path := range locks {
		if ctx.Err() != nil {
			break
		}
		ok, err := purgeOne(path, cutoff)
		if err != nil {
			errs = append(errs, err)
		}
		if ok {
			removed++
		}
	}
	return removed, errors.Join(errs...)
}

func purgeOne(lockPath string, cutoff time.Time) (bool, error) {
	dir := strings.TrimSuffix(lockPath, lockExt)
	unused := func() bool {
		info, err := os.Stat(lockPath)
		return err == nil && info.ModTime().Before(cutoff)
	}
	if _, err := os.Stat(dir); err != nil || !unused() {
		return false, nil
	}
	lock, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	defer func() { _ = lock.Close() }()
	if held, err := tryLock(lock, true); err != nil || !held || !unused() {
		return false, err
	}
	return true, os.RemoveAll(dir)
}
