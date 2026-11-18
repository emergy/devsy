package workspace

import (
	"fmt"
	"strings"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/ssh/agentfilter"
)

func resolveAgentSelection(
	workspace *provider.Workspace,
	requested []string,
	cfg *config.Config,
) (*provider.Workspace, error) {
	if workspace == nil {
		if requested != nil {
			return nil, fmt.Errorf("SSH agent key selection requires a workspace")
		}
		return nil, nil
	}
	keys, source, err := selectAgentKeys(workspace, requested, cfg)
	if err != nil {
		return nil, err
	}
	if workspace.IsPlatform() {
		if requested != nil || len(keys) > 0 {
			return nil, fmt.Errorf(
				"SSH agent key selection currently requires a locally managed workspace",
			)
		}
		source = ""
	}
	next := *workspace
	next.SSHAgentKeys, next.SSHAgentKeysSource = keys, source
	return &next, nil
}

func selectAgentKeys(
	workspace *provider.Workspace,
	requested []string,
	cfg *config.Config,
) ([]string, string, error) {
	if len(requested) == 1 && requested[0] == "context" {
		if cfg == nil {
			return nil, "", fmt.Errorf(
				"context configuration is required for inherited SSH agent keys",
			)
		}
		return contextAgentKeys(cfg)
	}
	if requested != nil {
		keys, err := agentfilter.Normalize(requested)
		return keys, provider.SSHAgentKeysWorkspace, err
	}
	return savedAgentKeys(workspace, cfg)
}

func savedAgentKeys(workspace *provider.Workspace, cfg *config.Config) ([]string, string, error) {
	switch workspace.SSHAgentKeysSource {
	case provider.SSHAgentKeysWorkspace:
		keys, err := agentfilter.Normalize(workspace.SSHAgentKeys)
		return keys, provider.SSHAgentKeysWorkspace, err
	case "":
		if len(workspace.SSHAgentKeys) > 0 {
			keys, err := agentfilter.Normalize(workspace.SSHAgentKeys)
			return keys, provider.SSHAgentKeysWorkspace, err
		}
	case provider.SSHAgentKeysContext:
		if cfg == nil {
			return nil, "", fmt.Errorf(
				"context configuration is required for inherited SSH agent keys",
			)
		}
	default:
		return nil, "", fmt.Errorf(
			"unknown SSH agent key selection source %q",
			workspace.SSHAgentKeysSource,
		)
	}
	return contextAgentKeys(cfg)
}

func contextAgentKeys(cfg *config.Config) ([]string, string, error) {
	if cfg == nil {
		return nil, "", nil
	}
	value := strings.TrimSpace(cfg.ContextOption(config.ContextOptionSSHAgentKeys))
	if value == "" {
		return nil, "", nil
	}
	selected := strings.Split(value, ",")
	for i := range selected {
		selected[i] = strings.TrimSpace(selected[i])
	}
	keys, err := agentfilter.Normalize(selected)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", config.ContextOptionSSHAgentKeys, err)
	}
	return keys, provider.SSHAgentKeysContext, nil
}
