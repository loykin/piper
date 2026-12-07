package commands

import (
	"fmt"

	"github.com/loykin/piper/internal/membertunnel"
	"github.com/spf13/cobra"
)

// newMemberCmd returns the `piper member` sub-command group: federation
// Member helpers (docs/design/federation.md).
func newMemberCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "member",
		Short: "federation Member helpers",
	}
	cmd.AddCommand(newMemberTokenCmd())
	return cmd
}

// newMemberTokenCmd prints a fresh enrollment token, to configure as the
// Home's home.members[<member id>] and the Member's home.enrollment_token.
func newMemberTokenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "token",
		Short: "print a new random Member enrollment token (32 bytes, base64url)",
		Long: "Print a new random enrollment token: 32 random bytes, base64url without padding.\n" +
			"Set it as home.members.<member id> on the Home and as home.enrollment_token on that Member.\n" +
			"The token never crosses the wire; both sides prove they hold it at enrollment.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), membertunnel.NewToken())
			return err
		},
	}
}
