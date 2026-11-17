package nvim

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
)

const goosWindows = "windows"

func TestVersionRequirement(t *testing.T) {
	for _, test := range []struct {
		output string
		valid  bool
	}{
		{"NVIM v0.9.5\nBuild type: Release", false},
		{"NVIM v0.10.0", true},
		{"NVIM v0.11.5", true},
		{"NVIM v0.12.0-dev-123", true},
		{"NVIM v1.0.0", true},
		{"VIM - Vi IMproved 9.1", false},
	} {
		if err := checkVersion([]byte(test.output)); (err == nil) != test.valid {
			t.Errorf("checkVersion(%q) = %v", test.output, err)
		}
	}
}

func TestReleaseArchitectures(t *testing.T) {
	for arch, asset := range map[string]string{"amd64": "nvim-linux-x86_64.tar.gz", "arm64": "nvim-linux-arm64.tar.gz"} {
		url, err := releaseURL(defaultVersion, arch)
		if err != nil || !strings.HasSuffix(url, "/"+asset) ||
			!strings.Contains(url, "/"+defaultVersion+"/") {
			t.Fatalf("releaseURL(%q) = %q, %v", arch, url, err)
		}
	}
	if _, err := releaseURL(defaultVersion, "386"); err == nil {
		t.Fatal("unsupported architecture was accepted")
	}
}

func TestServerCommandQuotesPaths(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("requires a POSIX container")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("requires a POSIX shell")
	}
	folder := t.TempDir()
	binary := filepath.Join(folder, "nvim ' $(touch injected)")
	// #nosec G306 -- Executable fixture inside the private test directory.
	if err := os.WriteFile(
		binary,
		[]byte("#!/bin/sh\nprintf '%s\\n' \"$PWD\" \"$@\"\n"),
		0o700,
	); err != nil {
		t.Fatal(err)
	}
	values := map[string]config.OptionValue{BinaryOption: {Value: binary}}
	// #nosec G204 -- Exercises quoting of an intentionally hostile path in a private test directory.
	output, err := exec.Command("sh", "-c", serverCommand(OpenParams{Folder: folder, Values: values})).
		CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	want := folder + "\n--embed\n.\n"
	if string(output) != want {
		t.Fatalf("got %q, want %q", output, want)
	}
	if _, err := os.Stat(filepath.Join(folder, "injected")); !os.IsNotExist(err) {
		t.Fatal("shell expansion executed")
	}
}

func TestInstallReusesCustomExecutable(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("requires a POSIX container")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("requires a POSIX shell")
	}
	for _, version := range []string{"v0.11.5", "v0.9.5"} {
		t.Run(version, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "nvim")
			// #nosec G306 -- Executable fixture inside a private test directory.
			if err := os.WriteFile(
				binary,
				[]byte("#!/bin/sh\necho 'NVIM "+version+"'\n"),
				0o700,
			); err != nil {
				t.Fatal(err)
			}
			err := NewServer("", map[string]config.OptionValue{
				BinaryOption: {Value: binary},
			}).Install()
			if (err == nil) != (version == "v0.11.5") {
				t.Fatalf("install with %s: %v", version, err)
			}
		})
	}
	err := NewServer("", map[string]config.OptionValue{
		BinaryOption: {Value: filepath.Join(t.TempDir(), "missing")},
	}).Install()
	if err == nil || !strings.Contains(err.Error(), "executable") {
		t.Fatalf("missing custom executable should fail without downloading: %v", err)
	}
}

func TestServerCommandRemoteEnvironment(t *testing.T) {
	if runtime.GOOS == goosWindows {
		t.Skip("requires a POSIX container")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("requires a POSIX shell")
	}
	t.Setenv("DEVSY_NVIM_REMOVE", "inherited")
	binary := filepath.Join(t.TempDir(), "nvim")
	// #nosec G306 -- Executable fixture inside a private test directory.
	if err := os.WriteFile(
		binary,
		[]byte("#!/bin/sh\nprintf '%s\\n' \"${DEVSY_NVIM_REMOVE-unset}\" \"$DEVSY_NVIM_SET\"\n"),
		0o700,
	); err != nil {
		t.Fatal(err)
	}
	p := OpenParams{
		Folder: t.TempDir(),
		Values: map[string]config.OptionValue{BinaryOption: {Value: binary}},
		Env: map[string]*string{
			"DEVSY_NVIM_REMOVE": nil,
			"DEVSY_NVIM_SET":    new("spaces ' $HOME; literal"),
		},
	}
	// #nosec G204 -- Exercises the generated command with controlled test values.
	output, err := exec.Command("sh", "-c", serverCommand(p)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	if string(output) != "unset\nspaces ' $HOME; literal\n" {
		t.Fatalf("unexpected environment: %q", output)
	}
}
