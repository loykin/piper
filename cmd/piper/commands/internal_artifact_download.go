package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/storage"
	"github.com/spf13/cobra"
)

func newInternalCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "internal",
		Short:  "Internal piper subcommands (not for direct user use)",
		Hidden: true,
	}
	cmd.AddCommand(newInternalArtifactDownloadCmd())
	return cmd
}

// newInternalArtifactDownloadCmd is the k8s serving init container: it
// downloads one model folder through the store access in --access-file (the
// per-service access Secret, a JSON proto.Access: the installation's /store
// and the project token).
func newInternalArtifactDownloadCmd() *cobra.Command {
	var accessFile, prefix, destination string
	cmd := &cobra.Command{
		Use:   "artifact-download",
		Short: "Download an artifact prefix into a local directory",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(accessFile) == "" || strings.TrimSpace(prefix) == "" || strings.TrimSpace(destination) == "" {
				return fmt.Errorf("--access-file, --prefix and --destination are required")
			}
			data, err := os.ReadFile(accessFile)
			if err != nil {
				return fmt.Errorf("read access file: %w", err)
			}
			var a proto.Access
			if err := json.Unmarshal(data, &a); err != nil {
				return fmt.Errorf("parse access file: %w", err)
			}
			if strings.TrimSpace(a.StorageURL) == "" {
				return fmt.Errorf("access file %s has no storage_url", accessFile)
			}
			store, err := storage.Open(a.StorageURL, a.Token)
			if err != nil {
				return err
			}
			return storage.DownloadDir(context.Background(), store, prefix, destination)
		},
	}
	cmd.Flags().StringVar(&accessFile, "access-file", "", "JSON store access (storage_url, token)")
	cmd.Flags().StringVar(&prefix, "prefix", "", "artifact key prefix")
	cmd.Flags().StringVar(&destination, "destination", "", "download destination")
	return cmd
}
