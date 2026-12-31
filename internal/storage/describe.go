package storage

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/loykin/piper/internal/settings"
)

func (s *LocalStore) Describe(context.Context) []settings.Item {
	out := []settings.Item{settings.Text("Kind", "Folder on this host"), settings.Text("Folder", s.root)}
	if free, err := freeDisk(s.secureRoot); err == nil {
		out = append(out, settings.Bytes("Free on Disk", free))
	}
	return out
}

func (s *LocalStore) HostFolder(key string) (string, bool) {
	name, err := localName(strings.TrimSuffix(key, "/")) // the prefix of a folder ends in one
	if err != nil {
		return "", false
	}
	return filepath.Join(s.root, filepath.FromSlash(name)), true
}

func (s *S3Store) Describe(ctx context.Context) []settings.Item {
	o := s.client.Options()
	endpoint := aws.ToString(o.BaseEndpoint)
	if endpoint == "" {
		endpoint = "Amazon S3"
	}
	return []settings.Item{
		settings.Text("Kind", "S3"),
		settings.Text("Bucket", s.bucket),
		settings.Text("Region", o.Region),
		settings.Address("Endpoint", endpoint),
		settings.Text("Versioning", s.versioning(ctx)),
	}
}

// versioning tells what it means for a file that Piper deletes.
func (s *S3Store) versioning(ctx context.Context) string {
	out, err := s.client.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: &s.bucket})
	if err != nil {
		var refused smithy.APIError
		if errors.As(err, &refused) && refused.ErrorCode() == "AccessDenied" {
			return "Unknown: the key may not read it (s3:GetBucketVersioning)"
		}
		return "Unknown"
	}
	switch out.Status {
	case types.BucketVersioningStatusEnabled:
		return "On: deleted files stay as older versions until a rule of the bucket removes them"
	case types.BucketVersioningStatusSuspended:
		return "Paused: versions made before stay until a rule of the bucket removes them"
	default:
		return "Off"
	}
}

func (s *S3Store) HostFolder(string) (string, bool) { return "", false }

func (s *HTTPStore) Describe(context.Context) []settings.Item {
	return []settings.Item{settings.Text("Kind", "HTTP"), settings.Address("Address", s.baseURL)}
}

func (s *HTTPStore) HostFolder(string) (string, bool) { return "", false }

func (s *MemStore) Describe(context.Context) []settings.Item {
	return []settings.Item{settings.Text("Kind", "Memory")}
}

func (s *MemStore) HostFolder(string) (string, bool) { return "", false }
