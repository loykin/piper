package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// UploadDir uploads all files under localDir to the store with the given prefix.
// localDir/foo/bar.txt → prefix/foo/bar.txt
func UploadDir(ctx context.Context, s Store, localDir, prefix string) error {
	return filepath.Walk(localDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(localDir, path)
		key := prefix + "/" + filepath.ToSlash(rel)
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		return s.Put(ctx, key, f, info.Size())
	})
}

// deleteBatch is the most keys one Delete call carries (the S3
// DeleteObjects limit).
const deleteBatch = 1000

// DeletePrefix deletes every object under prefix (a recursive List, then
// Delete in batches). A prefix with no objects is not an error. Callers
// pass a key prefix built by internal/objectkey, ending in "/".
func DeletePrefix(ctx context.Context, s Store, prefix string) error {
	objs, err := s.List(ctx, prefix, "")
	if err != nil {
		return fmt.Errorf("list %s: %w", prefix, err)
	}
	return deleteObjects(ctx, s, prefix, objs)
}

func deleteObjects(ctx context.Context, s Store, name string, objs []ObjectInfo) error {
	keys := make([]string, 0, len(objs))
	for _, o := range objs {
		if !o.IsDir {
			keys = append(keys, o.Key)
		}
	}
	for len(keys) > 0 {
		n := min(len(keys), deleteBatch)
		if err := s.Delete(ctx, keys[:n]...); err != nil {
			return fmt.Errorf("delete under %s: %w", name, err)
		}
		keys = keys[n:]
	}
	return nil
}

// ListPath lists the object whose key is path and every object under
// path + "/": path names whole segments, so "run/step/model" never matches
// a sibling such as "run/step/model-v2/…".
func ListPath(ctx context.Context, s Store, path string) ([]ObjectInfo, error) {
	path = strings.TrimSuffix(path, "/")
	listed, err := s.List(ctx, path, "")
	if err != nil {
		return nil, err
	}
	var objs []ObjectInfo
	for _, obj := range listed {
		if obj.Key == path || strings.HasPrefix(obj.Key, path+"/") {
			objs = append(objs, obj)
		}
	}
	return objs, nil
}

// DeletePath deletes the file or folder path names (ListPath). found is
// false when there is none.
func DeletePath(ctx context.Context, s Store, path string) (found bool, err error) {
	objs, err := ListPath(ctx, s, path)
	if err != nil {
		return false, fmt.Errorf("list %s: %w", path, err)
	}
	return len(objs) > 0, deleteObjects(ctx, s, path, objs)
}

// DownloadDir downloads the object or directory named by prefix into localDir.
// prefix/foo/bar.txt → localDir/foo/bar.txt
//
// prefix names a whole path segment: "run/step/model" matches the object
// "run/step/model" itself and everything under "run/step/model/", never a
// sibling such as "run/step/model-v2/…" that merely shares the string prefix.
// Returns an error if nothing matches.
func DownloadDir(ctx context.Context, s Store, prefix, localDir string) error {
	objs, err := ListPath(ctx, s, prefix)
	if err != nil {
		return err
	}
	if len(objs) == 0 {
		return fmt.Errorf("no objects found at prefix %q", prefix)
	}
	for _, obj := range objs {
		rel := strings.TrimPrefix(obj.Key, prefix)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			// Prefix exactly matches the key (single-file URI): save as basename.
			rel = filepath.Base(obj.Key)
		}
		dest := filepath.Join(localDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		rc, err := s.Get(ctx, obj.Key)
		if err != nil {
			return fmt.Errorf("get %s: %w", obj.Key, err)
		}
		f, err := os.Create(dest)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(f, rc)
		_ = rc.Close()
		_ = f.Close()
		if copyErr != nil {
			return fmt.Errorf("write %s: %w", dest, copyErr)
		}
	}
	return nil
}

// ServeHTTP streams the given key from the store directly to an http.ResponseWriter.
func ServeHTTP(ctx context.Context, s Store, key string, w http.ResponseWriter) error {
	rc, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	_, err = io.Copy(w, rc)
	return err
}

// UploadPath uploads localPath to the store under prefix.
// If localPath is a regular file, it is stored at prefix/filename.
// If localPath is a directory, all files within are stored under prefix/.
func UploadPath(ctx context.Context, s Store, localPath, prefix string) error {
	info, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		f, err := os.Open(localPath)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		return s.Put(ctx, prefix+"/"+info.Name(), f, info.Size())
	}
	return UploadDir(ctx, s, localPath, prefix)
}

// URL schemes Open accepts.
const (
	SchemeS3    = "s3"
	SchemeFile  = "file"
	SchemeHTTP  = "http"
	SchemeHTTPS = "https"
)

// Open creates a Store from a URL string.
//
// Supported schemes:
//
//	s3://bucket?region=…&endpoint=http://…&s3ForcePathStyle=true&accessKey=…&secretKey=…
//	file:///abs/path  or  file://./rel/path
//	http://…  or  https://…
//
// The URL can carry keys, so an error does not repeat it, nor what url.Parse says.
func Open(rawURL string, token string) (Store, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("the storage URL is not a valid URL")
	}
	switch u.Scheme {
	case SchemeS3:
		return openS3(u)
	case SchemeFile:
		// file:///abs/path  →  u.Host=="", u.Path=="/abs/path"
		// file://./rel      →  u.Host==".", u.Path=="/rel" — treat host+path
		root := u.Path
		if u.Host != "" && u.Host != "localhost" {
			root = u.Host + u.Path
		}
		return NewLocal(root)
	case SchemeHTTP, SchemeHTTPS:
		return NewHTTPStore(rawURL, token), nil
	default:
		return nil, errors.New("the storage URL must start with s3://, file://, http:// or https://")
	}
}
