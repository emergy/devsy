package up

import (
	"fmt"
	"os"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/ide/opener"
	"github.com/devsy-org/devsy/pkg/output"
)

func (cmd *UpCmd) validateNvimLaunch(ideName string) error {
	if ideName != string(config.IDENvim) || cmd.IDELaunch == opener.LaunchHeadless ||
		cmd.IDELaunch == opener.LaunchSkip {
		return nil
	}
	if os.Getenv("DEVSY_UI") == "true" {
		return fmt.Errorf(
			"neovim requires a CLI terminal; use devsy workspace up <workspace> --ide nvim",
		)
	}
	mode, err := output.ResolveMode(cmd.ResultFormat)
	if err != nil {
		return err
	}
	if mode == output.ModeJSON {
		return fmt.Errorf(
			"neovim requires plain output; use --result-format=plain or --ide-launch=headless",
		)
	}
	return nil
}
