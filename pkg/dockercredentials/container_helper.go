package dockercredentials

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"al.essio.dev/pkg/shellescape"
	"github.com/devsy-org/devsy/pkg/command"
	pkgconfig "github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/file"
)

const (
	containerHelperMarker = "# Devsy per-user Docker credential helper"
	containerPortFile     = "devsy-credentials.json"
)

func containerHelperPath() string {
	return filepath.Join("/usr/local/bin", pkgconfig.DockerCredentialHelperName)
}

// InstallContainerHelper runs during privileged container setup. The shared
// executable never contains a session port or any registry credentials.
func InstallContainerHelper() error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	return installContainerHelper(containerHelperPath(), binary)
}

func installContainerHelper(path, binary string) error {
	content := []byte(
		"#!/bin/sh\n" + containerHelperMarker + "\nexec " + shellescape.QuoteCommand([]string{
			binary, "internal", "agent", "docker-credentials",
		}) + ` "$@"` + "\n",
	)
	// #nosec G304 -- path is the fixed system helper or a test-owned fixture.
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read Docker credential helper: %w", err)
	}
	if bytes.Equal(existing, content) {
		// #nosec G302 -- the shared helper must be executable by workspace users.
		return os.Chmod(path, 0o755)
	}
	return replaceContainerHelper(path, content)
}

func replaceContainerHelper(path string, content []byte) error {
	// #nosec G301 -- workspace users need to traverse the shared executable directory.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".docker-credential-devsy-*")
	if err != nil {
		return fmt.Errorf("stage Docker credential helper: %w", err)
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	// #nosec G302 -- the shared helper must be executable by workspace users.
	if err := os.Chmod(temporary.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}

func checkContainerHelper(path string) error {
	// #nosec G304 -- inspect the fixed system helper installed by root setup.
	content, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(content, []byte(containerHelperMarker)) {
		return fmt.Errorf(
			"shared Docker credential helper is missing or outdated; run workspace up to install it",
		)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf(
			"shared Docker credential helper is not executable; run workspace up to install it",
		)
	}
	return nil
}

func writeContainerPort(userName, dir string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid Docker credentials server port %d", port)
	}
	content, err := json.Marshal(struct {
		Port int `json:"port"`
	}{port})
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(dir, ".devsy-credentials-*")
	if err != nil {
		return fmt.Errorf("create Docker credentials endpoint: %w", err)
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := file.Chown(userName, temporary.Name()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), filepath.Join(dir, containerPortFile))
}

// ContainerCredentialsPort resolves the current user's session endpoint at each
// invocation so user connections never have to rewrite the shared executable.
func ContainerCredentialsPort() (int, error) {
	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home, err := command.GetHome("")
		if err != nil {
			return 0, err
		}
		dir = filepath.Join(home, ".docker")
	}
	// #nosec G304 G703 -- Docker config paths belong to the invoking user.
	content, err := os.ReadFile(filepath.Join(dir, containerPortFile))
	if err != nil {
		return 0, fmt.Errorf("read Docker credentials endpoint: %w", err)
	}
	var endpoint struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal(content, &endpoint); err != nil {
		return 0, fmt.Errorf("decode Docker credentials endpoint: %w", err)
	}
	if endpoint.Port < 1 || endpoint.Port > 65535 {
		return 0, fmt.Errorf("invalid Docker credentials server port %d", endpoint.Port)
	}
	return endpoint.Port, nil
}
