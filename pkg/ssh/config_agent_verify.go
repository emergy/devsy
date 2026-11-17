package ssh

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"

	"github.com/devsy-org/devsy/pkg/config"
)

// VerifyAgentSocket checks effective settings only for owned managed entries.
// Unrestricted workspaces do not inspect or change existing OpenSSH behavior.
func VerifyAgentSocket(ctx context.Context, params AgentSocketParams) error {
	if params.Socket == "" {
		return nil
	}
	binary, err := exec.LookPath("ssh")
	if err != nil {
		return nil
	} // The built-in SSH client does not require OpenSSH.
	path, err := ResolveSSHConfigPath(params.ConfigPath)
	if err != nil {
		return err
	}
	hosts, err := ownedAgentHosts(params)
	if err != nil {
		return err
	}

	for _, host := range hosts {
		//nolint:gosec // ssh -G inspects existing SSH config without connecting.
		output, err := exec.CommandContext(ctx, binary, "-G", "-F", path, host).Output()
		if err != nil {
			return fmt.Errorf("inspect SSH agent forwarding for %s: %w", host, err)
		}
		if err := verifyAgentValue(output, host, params.Socket); err != nil {
			return err
		}
	}
	return nil
}

func ownedAgentHosts(params AgentSocketParams) ([]string, error) {
	target, err := resolveWriteTarget(params.ConfigPath, params.IncludePath)
	if err != nil {
		return nil, err
	}
	lines, err := readConfigLines(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	policy, err := newResolvedBlockPolicy(params.Owner, params.Workspace, "")
	if err != nil {
		return nil, err
	}
	hosts := []string{}
	candidates := []string{
		config.SSHHost(params.Workspace, params.Owner.Context),
		config.SSHHost(params.Workspace, ""),
	}
	for _, host := range candidates {
		if hasOwnedAgentBlock(lines, target, host, policy) {
			hosts = append(hosts, host)
		}
	}
	return hosts, nil
}

func hasOwnedAgentBlock(lines []string, file, host string, policy *blockPolicy) bool {
	for i, line := range lines {
		if !isMarkerLine(line, MarkerStartPrefix+host) {
			continue
		}
		end := managedBlockEnd(lines, i, MarkerEndPrefix+host)
		return policy.ownsLegacy(file, host, lines[i:end+1])
	}
	return false
}

func verifyAgentValue(output []byte, host, socket string) error {
	for line := range strings.SplitSeq(string(output), "\n") {
		keyword, value, ok := strings.Cut(line, " ")
		if !ok || keyword != "forwardagent" {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "no" || value == socket {
			return nil
		}
		return fmt.Errorf(
			"SSH config overrides the agent filter for %s; put the Devsy entry or Include before broader ForwardAgent rules",
			host,
		)
	}
	return fmt.Errorf("cannot verify the selected SSH agent filter for %s", host)
}
