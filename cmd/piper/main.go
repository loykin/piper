package main

import (
	"os"
	"runtime/debug"

	piper "github.com/loykin/piper"
	pipercmd "github.com/loykin/piper/cmd/piper/commands"
	cliconfig "github.com/loykin/piper/cmd/piper/config"
	"github.com/spf13/cobra"
)

var cfgFile string
var loader = cliconfig.NewLoader()

var rootCmd = &cobra.Command{
	Use:     "piper",
	Short:   "lightweight ML pipeline orchestrator",
	Version: version(),
	CompletionOptions: cobra.CompletionOptions{
		DisableDefaultCmd: true,
	},
	PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
		loader.SetConfigFile(cfgFile)
		return nil
	},
}

// version is what Go records in the binary: the tag it was built from, or the
// commit when it has none.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return info.Main.Version
}

func init() {
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default: "+cliconfig.DefaultConfigPath()+")")
}

func main() {
	factory := func() (*piper.Piper, error) { return pipercmd.NewPiper(loader) }
	rootCmd.AddCommand(pipercmd.Commands(loader, factory)...)
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
