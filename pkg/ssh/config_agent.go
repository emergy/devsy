package ssh

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/devsy-org/devsy/pkg/config"
)

type AgentSocketParams struct {
	Owner         Owner
	Workspace     string
	ConfigPath    string
	IncludePath   string
	Socket        string
	ResolveSocket func() (string, error)
}

// UpdateAgentSocket commits host policy together with its managed SSH entry.
// A disabled ForwardAgent stays disabled. Missing entries are created by up.
func UpdateAgentSocket(params AgentSocketParams, commit func() error) error {
	target, err := resolveWriteTarget(params.ConfigPath, params.IncludePath)
	if err != nil {
		return err
	}
	unlock, err := lockConfigFile(target)
	if err != nil {
		return err
	}
	defer unlock()
	if params.ResolveSocket != nil {
		params.Socket, err = params.ResolveSocket()
		if err != nil {
			return err
		}
	}
	return rewriteAgentTarget(target, params, commit)
}

func rewriteAgentTarget(target string, params AgentSocketParams, commit func() error) error {
	original, err := os.ReadFile(target) // #nosec G304 -- resolved managed SSH config path.
	if errors.Is(err, fs.ErrNotExist) {
		return runAliasCommit(commit)
	}
	if err != nil {
		return err
	}
	rewritten, err := agentSocketContent(original, target, params)
	if err != nil {
		return err
	}
	if rewritten == string(original) {
		return runAliasCommit(commit)
	}
	if err := writeFileAtomic(target, []byte(rewritten)); err != nil {
		return err
	}
	if err := runAliasCommit(commit); err != nil {
		return rollbackAliasTarget(target, original, err)
	}
	return nil
}

func agentSocketContent(original []byte, target string, params AgentSocketParams) (string, error) {
	policy, err := newResolvedBlockPolicy(params.Owner, params.Workspace, "")
	if err != nil {
		return "", err
	}
	host := config.SSHHost(params.Workspace, params.Owner.Context)
	lines := strings.Split(string(original), "\n")
	if err := rewriteAgentBlocks(
		lines,
		agentSocketBlock{file: target, host: host, policy: policy, socket: params.Socket},
	); err != nil {
		return "", err
	}
	legacy := config.SSHHost(params.Workspace, "")
	if legacy != host {
		if err := rewriteAgentBlocks(
			lines,
			agentSocketBlock{
				file:   target,
				host:   legacy,
				policy: policy,
				socket: params.Socket,
				legacy: true,
			},
		); err != nil {
			return "", err
		}
	}
	return strings.Join(lines, "\n"), nil
}

type agentSocketBlock struct {
	file, host, socket string
	legacy             bool
	policy             *blockPolicy
}

func rewriteAgentBlocks(lines []string, params agentSocketBlock) error {
	for i := 0; i < len(lines); i++ {
		if !isMarkerLine(lines[i], MarkerStartPrefix+params.host) {
			continue
		}
		end := managedBlockEnd(lines, i, MarkerEndPrefix+params.host)
		if params.legacy && !params.policy.ownsLegacy(params.file, params.host, lines[i:end+1]) {
			i = end
			continue
		}
		if err := params.policy.claim(params.file, params.host, lines[i:end+1]); err != nil {
			return err
		}
		if err := rewriteAgentOptions(lines[i:end+1], params.socket); err != nil {
			return err
		}

		i = end
	}
	return nil
}

func rewriteAgentOptions(block []string, socket string) error {
	found := false
	for i, line := range block {
		if !strings.EqualFold(sshConfigKeyword(line), "forwardagent") {
			continue
		}
		found = true
		if agentExplicitlyDisabled(line) {
			continue
		}
		ending := ""
		if strings.HasSuffix(line, "\r") {
			ending = "\r"
		}
		block[i] = "  ForwardAgent " + agentForwardingValue(true, socket) + ending
	}
	if found || socket == "" {
		return nil
	}
	return appendAgentOption(block, socket)
}

func appendAgentOption(block []string, socket string) error {
	index := firstHostLine(block, 0, len(block)-1)
	if index < 0 {
		return errors.New("managed SSH block has no Host directive")
	}
	ending := ""
	if strings.HasSuffix(block[index], "\r") {
		ending = "\r"
	}
	block[index] += "\n  ForwardAgent " + agentForwardingValue(true, socket) + ending
	return nil
}

func agentExplicitlyDisabled(line string) bool {
	args := configArguments(line)
	return len(args) == 1 && strings.EqualFold(args[0], "no")
}

func agentForwardingValue(enabled bool, socket string) string {
	if !enabled {
		return "no"
	}
	if socket == "" {
		return "yes"
	}
	return strconv.Quote(strings.ReplaceAll(socket, "%", "%%"))
}
