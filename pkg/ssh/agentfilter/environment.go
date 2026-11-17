package agentfilter

import (
	"os"
	"strings"
)

// ProviderEnvironment also covers external provider commands using native SSH.
// With no selected filter it returns the original environment unchanged.
func ProviderEnvironment(environ []string) []string {
	socket := os.Getenv(SocketEnvironment)
	if socket == "" {
		return environ
	}
	if environ == nil {
		environ = os.Environ()
	}
	result := make([]string, 0, len(environ)+2)
	for _, entry := range environ {
		if strings.HasPrefix(entry, "SSH_AUTH_SOCK=") ||
			strings.HasPrefix(entry, SocketEnvironment+"=") {
			continue
		}
		result = append(result, entry)
	}
	return append(result, "SSH_AUTH_SOCK="+socket, SocketEnvironment+"="+socket)
}
