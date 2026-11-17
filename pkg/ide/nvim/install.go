package nvim

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/devsy-org/devsy/pkg/command"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/extract"
	"github.com/devsy-org/devsy/pkg/ide"
	"github.com/devsy-org/devsy/pkg/log"
)

type Server struct {
	userName string
	values   map[string]config.OptionValue
}

func NewServer(userName string, values map[string]config.OptionValue) *Server {
	return &Server{userName: userName, values: values}
}

// Install reuses the image's Neovim, or installs a container-native binary.
// It never loads user configuration or starts an editor during image setup.
func (s *Server) Install() error {
	probe := userCommand(s.userName, resolveBinary(s.values)+`"$nvim_binary" --version`)
	output, err := probe.CombinedOutput()
	if err == nil {
		return checkVersion(output)
	}
	if Options.GetValue(s.values, BinaryOption) != defaultBinary {
		return fmt.Errorf("container Neovim executable: %w", command.WrapCommandError(output, err))
	}
	if runtime.GOOS != "linux" {
		return fmt.Errorf(
			"automatic Neovim installation requires Linux; install nvim in the container image",
		)
	}
	if _, statErr := os.Stat("/etc/alpine-release"); statErr == nil {
		log.Info("Installing Neovim using apk")
		output, err = exec.Command("apk", "add", "--no-cache", "neovim").CombinedOutput()
	} else {
		output = nil
		err = s.download()
	}
	if err != nil {
		return fmt.Errorf("install Neovim: %w", command.WrapCommandError(output, err))
	}
	output, err = userCommand(
		s.userName,
		resolveBinary(s.values)+`"$nvim_binary" --version`,
	).CombinedOutput()
	if err != nil {
		return fmt.Errorf(
			"cannot run container Neovim; install a compatible nvim in the image: %w",
			command.WrapCommandError(output, err),
		)
	}
	return checkVersion(output)
}

func releaseURL(version, arch string) (string, error) {
	if arch == "amd64" {
		arch = "x86_64"
	} else if arch != "arm64" {
		return "", fmt.Errorf("no Neovim release for %s; install nvim in the image", arch)
	}
	return fmt.Sprintf(
		"https://github.com/neovim/neovim/releases/download/%s/nvim-linux-%s.tar.gz",
		version,
		arch,
	), nil
}

func (s *Server) download() error {
	version := Options.GetValue(s.values, VersionOption)
	if !releaseVersionPattern.MatchString(version) {
		return fmt.Errorf("invalid Neovim version %q", version)
	}
	url, err := releaseURL(version, runtime.GOARCH)
	if err != nil {
		return err
	}
	location := installDir(s.values)
	log.Infof("Downloading Neovim %s", version)
	if err = ide.DownloadAndExtract(
		context.Background(),
		url,
		location,
		extract.StripLevels(1),
	); err != nil {
		return err
	}
	return checkExecutable(filepath.Join(location, "bin/nvim"))
}

func checkExecutable(binary string) error {
	// #nosec G204 -- Executes the selected editor runtime with a fixed --version argument.
	output, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf(
			"neovim release cannot run in this image: %w",
			command.WrapCommandError(output, err),
		)
	}
	return checkVersion(output)
}
