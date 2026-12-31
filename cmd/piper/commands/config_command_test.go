package commands

import (
	"testing"

	cliconfig "github.com/loykin/piper/cmd/piper/config"
)

func TestConfigCommandDoesNotExposeInit(t *testing.T) {
	cmd := newConfigCmd(cliconfig.NewLoader())
	if found, _, err := cmd.Find([]string{"init"}); err == nil && found != cmd {
		t.Fatal("config init should not be exposed")
	}
}
