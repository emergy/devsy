package up

import (
	"testing"

	"github.com/devsy-org/devsy/cmd/flags"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/ide/opener"
	"github.com/devsy-org/devsy/pkg/output"
)

func TestNvimLaunchOutput(t *testing.T) {
	for _, test := range []struct {
		name    string
		mode    opener.IDELaunchMode
		format  string
		desktop string
		allowed bool
	}{
		{"plain CLI", opener.LaunchAuto, output.ModePlain, "", true},
		{"JSON CLI", opener.LaunchAuto, output.ModeJSON, "", false},
		{"Desktop", opener.LaunchAuto, output.ModePlain, "true", false},
		{"headless Desktop", opener.LaunchHeadless, output.ModeJSON, "true", true},
		{"skip", opener.LaunchSkip, output.ModeJSON, "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("DEVSY_UI", test.desktop)
			cmd := &UpCmd{IDELaunch: test.mode, GlobalFlags: &flags.GlobalFlags{}}
			cmd.ResultFormat = test.format
			err := cmd.validateNvimLaunch(string(config.IDENvim))
			if (err == nil) != test.allowed {
				t.Fatalf("validateNvimLaunch: %v, allowed=%v", err, test.allowed)
			}
		})
	}
}
