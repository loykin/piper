package commands

import (
	"fmt"
	"os"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/spf13/cobra"
)

func newParseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "parse [pipeline.yaml]",
		Short: "validate a pipeline YAML without running it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pl, err := pipeline.ParseFile(args[0])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(os.Stdout, "ok: %s (%d steps)\n", pl.Metadata.Name, len(pl.Spec.Steps))
			return nil
		},
	}
}
