package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	cliconfig "github.com/loykin/piper/cmd/piper/config"
	"github.com/loykin/piper/internal/auth"
	"github.com/loykin/piper/internal/security"
	storemod "github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/controlstore"
	"github.com/loykin/piper/internal/store/controlstore/postgres"
	sqlitestore "github.com/loykin/piper/internal/store/controlstore/sqlite"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// newUserCmd returns the `piper user` sub-command group.
func newUserCmd(loader *cliconfig.Loader) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "user",
		Short: "manage piper users",
	}
	cmd.AddCommand(
		newUserCreateCmd(loader),
		newUserListCmd(loader),
		newUserResetPasswordCmd(loader),
		newUserDeleteCmd(loader),
	)
	return cmd
}

// openControlRepos opens the configured control-plane database directly —
// no Piper instance is created, so background goroutines and queue loops are
// not started. Users, sessions and memberships live only there.
func openControlRepos(cfg cliconfig.RootConfig) (*controlstore.Repos, error) {
	db := cfg.Server.DB.Control
	path := db.Path
	if (db.Driver == "" || db.Driver == "sqlite") && path == "" {
		dataDir := cfg.Server.DataDir
		if dataDir == "" {
			dataDir = "./piper-outputs"
		}
		path = filepath.Join(dataDir, "control.db")
	}
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return nil, fmt.Errorf("create database directory for %q: %w", path, err)
		}
	}
	repos, err := controlstore.Open(storemod.DBConfig{Driver: db.Driver, Path: path, DSN: db.DSN})
	if err != nil {
		return nil, fmt.Errorf("open control db: %w", err)
	}
	return repos, nil
}

// openAuthProvider opens the configured database and returns an auth.Provider.
func openAuthProvider(loader *cliconfig.Loader) (*auth.Provider, func() error, error) {
	cfg, loadErr := loader.Load()
	if loadErr != nil {
		return nil, nil, loadErr
	}
	repos, err := openControlRepos(cfg)
	if err != nil {
		return nil, nil, err
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = repos.Close()
		}
	}()

	signingKey := cfg.Server.AuthSigningKey
	if signingKey == "" {
		signingKey = "cli-placeholder" // CLI only needs user management, not token issuing
	}

	executor := repos.Executor()
	var (
		users       auth.UserRepository
		members     security.ProjectMemberRepository
		sessions    auth.SessionRepository
		agentTokens auth.AgentTokenRepository
	)
	if repos.Driver() == "postgres" {
		users = postgres.NewUserRepo(executor, storemod.PrimarySource)
		members = postgres.NewMemberRepo(executor, storemod.PrimarySource)
		sessions = postgres.NewSessionRepo(executor, storemod.PrimarySource)
		agentTokens = postgres.NewAgentTokenRepo(executor, storemod.PrimarySource)
	} else {
		users = sqlitestore.NewUserRepo(executor, storemod.PrimarySource)
		members = sqlitestore.NewMemberRepo(executor, storemod.PrimarySource)
		sessions = sqlitestore.NewSessionRepo(executor, storemod.PrimarySource)
		agentTokens = sqlitestore.NewAgentTokenRepo(executor, storemod.PrimarySource)
	}

	provider := auth.New(auth.Config{SigningKey: []byte(signingKey)}, users, members, sessions, agentTokens)
	closeOnError = false
	return provider, repos.Close, nil
}

func newUserCreateCmd(loader *cliconfig.Loader) *cobra.Command {
	var username string
	var admin bool

	cmd := &cobra.Command{
		Use:   "create",
		Short: "create a new user",
		Long: `Create a new piper user.  The password is read interactively from the terminal.

Example:
  piper user create --username admin --admin`,
		PreRunE: makePreRunE(loader),
		RunE: func(_ *cobra.Command, _ []string) error {
			if username == "" {
				return fmt.Errorf("--username is required")
			}

			password, err := readPassword()
			if err != nil {
				return err
			}

			provider, closeDB, err := openAuthProvider(loader)
			if err != nil {
				return err
			}
			defer func() { _ = closeDB() }()

			u, err := provider.CreateUser(context.Background(), security.CreateUserInput{
				Username:    username,
				Password:    password,
				SystemAdmin: admin,
			})
			if err != nil {
				return fmt.Errorf("create user: %w", err)
			}
			fmt.Printf("Created user %s (id: %s)\n", u.Username, u.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&username, "username", "", "Login username (required)")
	cmd.Flags().BoolVar(&admin, "admin", false, "Grant system admin privileges")
	return cmd
}

// readPassword asks for a password on the terminal without showing it.
func readPassword() (string, error) {
	_, _ = fmt.Fprint(os.Stderr, "Password: ")
	password, err := term.ReadPassword(int(syscall.Stdin))
	_, _ = fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}
	return string(password), nil
}

// newUserResetPasswordCmd is the way back in when no admin can sign in to
// reset a password on the Users page.
func newUserResetPasswordCmd(loader *cliconfig.Loader) *cobra.Command {
	return &cobra.Command{
		Use:   "reset-password <username>",
		Short: "set a user's password and revoke all sessions",
		Long: `Set a user's password and end all of their sessions.  The password is read
interactively from the terminal, and the user keeps it: to hand out a temporary
one, use Reset Password on the Users page.

Example:
  piper user reset-password admin`,
		Args:    cobra.ExactArgs(1),
		PreRunE: makePreRunE(loader),
		RunE: func(_ *cobra.Command, args []string) error {
			password, err := readPassword()
			if err != nil {
				return err
			}
			provider, closeDB, err := openAuthProvider(loader)
			if err != nil {
				return err
			}
			defer func() { _ = closeDB() }()

			ctx := context.Background()
			u, err := provider.FindUser(ctx, args[0])
			if err != nil {
				return fmt.Errorf("find user: %w", err)
			}
			if u == nil {
				return fmt.Errorf("no user named %q", args[0])
			}
			if err := provider.ResetPassword(ctx, u.ID, password, false); err != nil {
				return fmt.Errorf("reset password: %w", err)
			}
			fmt.Printf("Changed the password of %s\n", u.Username)
			return nil
		},
	}
}

func newUserListCmd(loader *cliconfig.Loader) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "list all users",
		PreRunE: makePreRunE(loader),
		RunE: func(_ *cobra.Command, _ []string) error {
			provider, closeDB, err := openAuthProvider(loader)
			if err != nil {
				return err
			}
			defer func() { _ = closeDB() }()

			page, err := provider.ListUsers(context.Background(), security.PeopleFilter{})
			if err != nil {
				return err
			}
			if page.Total == 0 {
				fmt.Println("No users.")
				return nil
			}
			fmt.Printf("%-36s  %-30s  %-5s  %s\n", "ID", "Username", "Admin", "Status")
			for _, u := range page.Items {
				adminStr := ""
				if u.SystemAdmin {
					adminStr = "yes"
				}
				status := "active"
				switch {
				case u.Pending:
					status = "waiting for approval"
				case u.Disabled:
					status = "disabled"
				}
				fmt.Printf("%-36s  %-30s  %-5s  %s\n", u.ID, u.Username, adminStr, status)
			}
			return nil
		},
	}
}

func newUserDeleteCmd(loader *cliconfig.Loader) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <id>",
		Short:   "delete a user and revoke all sessions",
		Args:    cobra.ExactArgs(1),
		PreRunE: makePreRunE(loader),
		RunE: func(_ *cobra.Command, args []string) error {
			provider, closeDB, err := openAuthProvider(loader)
			if err != nil {
				return err
			}
			defer func() { _ = closeDB() }()

			if err := provider.DeleteUser(context.Background(), args[0]); err != nil {
				return fmt.Errorf("delete user: %w", err)
			}
			fmt.Printf("Deleted user %s\n", args[0])
			return nil
		},
	}
}
