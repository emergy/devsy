//nolint:gosec // Tests create and execute temporary helper scripts and return synthetic credentials.
package dockercredentials

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/docker/cli/cli/config"
	"github.com/stretchr/testify/require"
)

func TestContainerHelperActionForwarding(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "devsy with spaces")
	require.NoError(t, os.WriteFile(binary, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o755))
	helper := filepath.Join(dir, "docker-credential-devsy")
	require.NoError(t, installContainerHelper(helper, binary))
	require.NoError(t, checkContainerHelper(helper))
	output, err := exec.Command(helper, "get").Output()
	require.NoError(t, err)
	require.Equal(t, "internal\nagent\ndocker-credentials\nget\n", string(output))
}

func TestContainerSessionsLeaveSharedHelperUntouched(t *testing.T) {
	shared := t.TempDir()
	helper := filepath.Join(shared, "docker-credential-devsy")
	require.NoError(t, installContainerHelper(helper, "/usr/local/bin/devsy"))
	original, err := os.ReadFile(helper)
	require.NoError(t, err)
	require.NoError(t, os.Chmod(helper, 0o555))
	require.NoError(t, os.Chmod(shared, 0o555))
	t.Cleanup(func() { require.NoError(t, os.Chmod(shared, 0o755)) })
	before, err := os.Stat(helper)
	require.NoError(t, err)

	for _, username := range []string{"first-session", "second-session"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.NoError(
				t,
				json.NewEncoder(w).
					Encode(&Credentials{ServerURL: testRegistry, Username: username, Secret: "fixture"}),
			)
		}))
		t.Cleanup(server.Close)
		dir := t.TempDir()
		require.NoError(
			t,
			os.WriteFile(
				filepath.Join(dir, "config.json"),
				[]byte(`{"credHelpers":{"example.com":"custom"},"detachKeys":"ctrl-e,e"}`),
				0o600,
			),
		)
		for range 2 {
			require.NoError(
				t,
				configureContainerCredentials("", dir, helper, parsePort(server.URL)),
			)
		}
		t.Setenv("DOCKER_CONFIG", dir)
		port, err := ContainerCredentialsPort()
		require.NoError(t, err)
		name, _, err := NewHelper(port).Get(testRegistry)
		require.NoError(t, err)
		require.Equal(t, username, name)
		cfg, err := config.Load(dir)
		require.NoError(t, err)
		require.Equal(t, "devsy", cfg.CredentialsStore)
		require.Equal(t, "custom", cfg.CredentialHelpers["example.com"])
		require.Equal(t, "ctrl-e,e", cfg.DetachKeys)
		endpoint, err := os.Stat(filepath.Join(dir, containerPortFile))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), endpoint.Mode().Perm())
		files, err := filepath.Glob(filepath.Join(dir, ".devsy-credentials-*"))
		require.NoError(t, err)
		require.Empty(t, files)
	}
	after, err := os.Stat(helper)
	require.NoError(t, err)
	require.Equal(t, before.ModTime(), after.ModTime())
	current, err := os.ReadFile(helper)
	require.NoError(t, err)
	require.Equal(t, original, current)
}

func TestContainerEndpointValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	_, err := ContainerCredentialsPort()
	require.Error(t, err)
	for _, content := range []string{`{`, `{}`, `{"port":0}`, `{"port":65536}`, `{"port":-1}`} {
		require.NoError(
			t,
			os.WriteFile(filepath.Join(dir, containerPortFile), []byte(content), 0o600),
		)
		_, err := ContainerCredentialsPort()
		require.Error(t, err)
	}
	require.Error(t, writeContainerPort("", dir, 0))
	require.NoError(t, writeContainerPort("", dir, 12345))
	t.Setenv("DOCKER_CONFIG", "")
	t.Setenv("HOME", filepath.Dir(dir))
	// A separate user's default config must not reuse the overridden endpoint.
	_, err = ContainerCredentialsPort()
	require.Error(t, err)
}

func TestContainerHelperMustBeProvisioned(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "missing-helper")
	configDir := filepath.Join(dir, "docker")
	require.ErrorContains(
		t,
		configureContainerCredentials("", configDir, helper, 12345),
		"run workspace up",
	)
	_, err := os.Stat(configDir)
	require.True(t, os.IsNotExist(err))
	require.NoError(t, os.WriteFile(helper, []byte("#!/bin/sh\nold helper"), 0o755))
	require.ErrorContains(
		t,
		configureContainerCredentials("", configDir, helper, 12345),
		"outdated",
	)
	require.NoError(t, installContainerHelper(helper, "/usr/local/bin/devsy"))
	require.NoError(t, os.Chmod(helper, 0o644))
	require.ErrorContains(t, checkContainerHelper(helper), "not executable")
}

func TestContainerReconnectUpdatesDefaultEndpoint(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOCKER_CONFIG", "")
	dir := filepath.Join(home, ".docker")
	require.NoError(t, os.Mkdir(dir, 0o700))
	for _, expected := range []int{12345, 23456} {
		require.NoError(t, writeContainerPort("", dir, expected))
		actual, err := ContainerCredentialsPort()
		require.NoError(t, err)
		require.Equal(t, expected, actual)
	}
}
