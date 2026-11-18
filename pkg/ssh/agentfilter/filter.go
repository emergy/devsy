// Package agentfilter restricts an existing SSH agent without exporting private keys.
package agentfilter

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const SocketEnvironment = "DEVSY_FILTERED_SSH_AUTH_SOCK"

var ErrDenied = errors.New("SSH agent operation denied by workspace key policy")

// Normalize validates SHA-256 fingerprints. The sole value "all" clears a policy.
func Normalize(keys []string) ([]string, error) {
	if len(keys) == 1 && keys[0] == "all" {
		return nil, nil
	}
	result := []string(nil)
	for _, key := range keys {
		if !validFingerprint(key) {
			return nil, fmt.Errorf(
				"invalid SSH agent key fingerprint %q: use ssh-add -l SHA256 output, or all alone",
				key,
			)
		}
		if !slices.Contains(result, key) {
			result = append(result, key)
		}
	}
	slices.Sort(result)
	return result, nil
}

// Filter permits identity listing and signing only. It never exposes mutation
// methods or opaque extensions, even when every upstream identity is permitted.
type Filter struct {
	upstream agent.ExtendedAgent
	keys     map[string]bool
}

func New(upstream agent.ExtendedAgent, keys []string) (*Filter, error) {
	normalized, err := Normalize(keys)
	if err != nil {
		return nil, err
	}
	if len(normalized) == 0 {
		return nil, errors.New("an agent filter requires at least one fingerprint")
	}
	allowed := make(map[string]bool, len(normalized))
	for _, key := range normalized {
		allowed[key] = true
	}
	return &Filter{upstream: upstream, keys: allowed}, nil
}

func (f *Filter) List() ([]*agent.Key, error) {
	keys, err := f.upstream.List()
	if err != nil {
		return nil, err
	}
	result := []*agent.Key{}
	for _, key := range keys {
		parsed, err := ssh.ParsePublicKey(key.Blob)
		if err != nil {
			return nil, err
		}
		if f.keys[keyFingerprint(parsed)] {
			result = append(result, key)
		}
	}
	return result, nil
}

func (f *Filter) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return f.SignWithFlags(key, data, 0)
}

func (f *Filter) SignWithFlags(
	key ssh.PublicKey,
	data []byte,
	flags agent.SignatureFlags,
) (*ssh.Signature, error) {
	if !f.keys[keyFingerprint(key)] {
		return nil, ErrDenied
	}
	return f.upstream.SignWithFlags(key, data, flags)
}

func (f *Filter) Add(agent.AddedKey) error       { return ErrDenied }
func (f *Filter) Remove(ssh.PublicKey) error     { return ErrDenied }
func (f *Filter) RemoveAll() error               { return ErrDenied }
func (f *Filter) Lock([]byte) error              { return ErrDenied }
func (f *Filter) Unlock([]byte) error            { return ErrDenied }
func (f *Filter) Signers() ([]ssh.Signer, error) { return nil, ErrDenied }

func (f *Filter) Extension(
	string,
	[]byte,
) ([]byte, error) {
	return nil, agent.ErrExtensionUnsupported
}

func validFingerprint(key string) bool {
	encoded, ok := strings.CutPrefix(key, "SHA256:")
	digest, err := base64.RawStdEncoding.DecodeString(encoded)
	return ok && err == nil && len(digest) == 32 &&
		base64.RawStdEncoding.EncodeToString(digest) == encoded
}

func keyFingerprint(key ssh.PublicKey) string {
	parsed, err := ssh.ParsePublicKey(key.Marshal())
	if err != nil {
		return ""
	}
	key = parsed
	if certificate, ok := key.(*ssh.Certificate); ok {
		key = certificate.Key
	}
	return ssh.FingerprintSHA256(key)
}

// ValidateSelection also accepts the CLI request to return to context defaults.
func ValidateSelection(keys []string) error {
	if len(keys) == 1 && keys[0] == "context" {
		return nil
	}
	_, err := Normalize(keys)
	return err
}
