// Package nvim integrates a container-side Neovim with its local terminal UI.
package nvim

import (
	"fmt"
	"maps"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"

	"al.essio.dev/pkg/shellescape"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/ide"
)

const (
	VersionOption            = "VERSION"
	BinaryOption             = "BINARY"
	LocalBinaryOption        = "LOCAL_BINARY"
	defaultVersion           = "v0.11.5"
	defaultBinary            = "nvim"
	releaseVersionExpression = `^v0\.(1[1-9]|[2-9][0-9])\.[0-9]+$`
)

var Options = ide.Options{
	VersionOption: {
		Name:              VersionOption,
		Description:       "Neovim release to download if nvim is missing (Linux glibc amd64/arm64); Alpine uses apk",
		Default:           defaultVersion,
		ValidationPattern: releaseVersionExpression,
		ValidationMessage: "Use a Neovim release tag, e.g. v0.11.5 (0.11 or newer)",
	},
	BinaryOption: {
		Name:        BinaryOption,
		Description: "Container Neovim executable; a custom path must already exist",
		Default:     defaultBinary,
	},
	LocalBinaryOption: {
		Name:        LocalBinaryOption,
		Description: "Local Neovim executable used for --remote-ui (0.10 or newer)",
		Default:     defaultBinary,
	},
}

func installDir(values map[string]config.OptionValue) string {
	return path.Join("/opt/devsy/nvim", Options.GetValue(values, VersionOption))
}

// resolveBinary selects an existing executable before the private installation.
// All option values are quoted as single shell arguments.
func resolveBinary(values map[string]config.OptionValue) string {
	binary := Options.GetValue(values, BinaryOption)
	script := "nvim_binary=$(command -v " + shellescape.Quote(binary) + ")"
	if binary == defaultBinary {
		fallback := shellescape.Quote(path.Join(installDir(values), "bin/nvim"))
		script += " || { test -x " + fallback + " && nvim_binary=" + fallback + "; }"
	}
	return script + " || { echo 'Neovim is missing in the container; " +
		"install it in the image or run devsy workspace up --ide nvim' >&2; exit 1; }\n"
}

func userCommand(userName, script string) *exec.Cmd {
	if userName != "" {
		// #nosec G204 -- User and shell script are explicit integration inputs; values are shell-quoted.
		return exec.Command("su", userName, "-l", "-c", script)
	}
	// #nosec G204 -- The generated script quotes every configurable argument.
	return exec.Command("sh", "-l", "-c", script)
}

var (
	versionPattern        = regexp.MustCompile(`(?m)^NVIM v([0-9]+)\.([0-9]+)\.`)
	releaseVersionPattern = regexp.MustCompile(releaseVersionExpression)
)

func checkVersion(output []byte) error {
	match := versionPattern.FindSubmatch(output)
	if len(match) != 3 {
		return fmt.Errorf(
			"cannot determine Neovim version from %q",
			strings.SplitN(string(output), "\n", 2)[0],
		)
	}
	if string(match[1]) == "0" && (len(match[2]) < 2 || string(match[2]) < "10") {
		return fmt.Errorf("neovim 0.10 or newer is required, found %s", match[0])
	}
	return nil
}

func serverCommand(p OpenParams) string {
	args := []string{"--embed", "."}
	env := []string{"env"}
	keys := slices.Sorted(maps.Keys(p.Env))
	for _, key := range keys {
		if p.Env[key] == nil {
			env = append(env, "-u", key)
		}
	}
	env = append(env, "--")
	for _, key := range keys {
		if value := p.Env[key]; value != nil {
			env = append(env, key+"="+*value)
		}
	}
	script := resolveBinary(p.Values) + "cd " + shellescape.Quote(p.Folder) +
		" && exec " + shellescape.QuoteCommand(env) + " \"$nvim_binary\" " + shellescape.QuoteCommand(args)
	return shellescape.QuoteCommand([]string{"sh", "-l", "-c", script})
}
