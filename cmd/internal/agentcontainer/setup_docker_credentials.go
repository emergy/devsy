//go:build !windows

package agentcontainer

import (
	"github.com/devsy-org/devsy/pkg/dockercredentials"
	"github.com/devsy-org/devsy/pkg/log"
	"github.com/devsy-org/devsy/pkg/provider"
)

func installDockerCredentialHelper(info *provider.ContainerWorkspaceInfo) {
	if info.Agent.InjectDockerCredentials == "false" {
		return
	}
	// Dockerless rootfs preparation must finish before installing the shared file.
	if err := dockercredentials.InstallContainerHelper(); err != nil {
		log.Warnf("Docker credential helper installation unavailable: %v", err)
	}
}
