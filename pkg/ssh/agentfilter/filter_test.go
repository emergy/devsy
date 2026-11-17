package agentfilter

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"net"
	"testing"

	"github.com/stretchr/testify/suite"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

type FilterSuite struct {
	suite.Suite
	source       agent.ExtendedAgent
	keys         []ssh.PublicKey
	fingerprints []string
}

func TestFilterSuite(t *testing.T) { suite.Run(t, new(FilterSuite)) }

func (s *FilterSuite) SetupTest() {
	s.source = agent.NewKeyring().(agent.ExtendedAgent)
	s.keys = nil
	s.fingerprints = nil
	for range 3 {
		public, private, err := ed25519.GenerateKey(rand.Reader)
		s.Require().NoError(err)
		s.Require().NoError(s.source.Add(agent.AddedKey{PrivateKey: private}))
		key, err := ssh.NewPublicKey(public)
		s.Require().NoError(err)
		s.keys = append(s.keys, key)
		s.fingerprints = append(s.fingerprints, ssh.FingerprintSHA256(key))
	}
}

func (s *FilterSuite) TestWireListingAndSigningOnlySelectedKeys() {
	filtered, err := New(s.source, []string{s.fingerprints[0], s.fingerprints[2]})
	s.Require().NoError(err)
	client := s.wire(filtered)
	listed, err := client.List()
	s.Require().NoError(err)
	s.Len(listed, 2)
	data := []byte("sign only allowed identities")
	for _, index := range []int{0, 2} {
		signature, err := client.Sign(s.keys[index], data)
		s.Require().NoError(err)
		s.NoError(s.keys[index].Verify(data, signature))
	}
	_, err = client.Sign(s.keys[1], data)
	s.Error(err, "knowing an unlisted public key must not bypass the allowlist")
	originals, err := s.source.List()
	s.Require().NoError(err)
	s.Len(originals, 3)
}

func (s *FilterSuite) TestAgentMutationsAndExtensionsCannotReachSource() {
	filtered, err := New(s.source, s.fingerprints[:1])
	s.Require().NoError(err)
	client := s.wire(filtered)
	_, private, err := ed25519.GenerateKey(rand.Reader)
	s.Require().NoError(err)
	s.Error(client.Add(agent.AddedKey{PrivateKey: private}))
	s.Error(client.Remove(s.keys[0]))
	s.Error(client.RemoveAll())
	s.Error(client.Lock([]byte("blocked")))
	s.Error(client.Unlock([]byte("blocked")))
	_, err = client.Extension("unknown@example.com", []byte("blocked"))
	s.Error(err)
	originals, err := s.source.List()
	s.Require().NoError(err)
	s.Len(originals, 3)
	_, err = s.source.Sign(s.keys[1], []byte("source agent is unchanged"))
	s.NoError(err)
}

func (s *FilterSuite) TestRSAFlagsArePreserved() {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	s.Require().NoError(err)
	s.Require().NoError(s.source.Add(agent.AddedKey{PrivateKey: private}))
	public, err := ssh.NewPublicKey(&private.PublicKey)
	s.Require().NoError(err)
	filtered, err := New(s.source, []string{ssh.FingerprintSHA256(public)})
	s.Require().NoError(err)
	client := s.wire(filtered)
	signature, err := client.SignWithFlags(public, []byte("rsa"), agent.SignatureFlagRsaSha512)
	s.Require().NoError(err)
	s.Equal(ssh.KeyAlgoRSASHA512, signature.Format)
	s.NoError(public.Verify([]byte("rsa"), signature))
}

func (s *FilterSuite) TestUnlockAndRemovalAreVisibleWithoutRestart() {
	filtered, err := New(s.source, s.fingerprints[:1])
	s.Require().NoError(err)
	client := s.wire(filtered)
	s.Require().NoError(s.source.Lock([]byte("local-owner")))
	keys, err := client.List()
	s.Require().NoError(err)
	s.Empty(keys)
	s.Require().NoError(s.source.Unlock([]byte("local-owner")))
	keys, err = client.List()
	s.Require().NoError(err)
	s.Len(keys, 1)
	s.Require().NoError(s.source.Remove(s.keys[0]))
	keys, err = client.List()
	s.Require().NoError(err)
	s.Empty(keys)
	_, err = client.Sign(s.keys[0], []byte("removed by KeePassXC"))
	s.Error(err)
}

func (s *FilterSuite) TestNormalizeRejectsAmbiguousAndInvalidSelections() {
	normalized, err := Normalize([]string{s.fingerprints[2], s.fingerprints[0], s.fingerprints[2]})
	s.Require().NoError(err)
	s.Len(normalized, 2)
	s.IsIncreasing(normalized)
	invalid := [][]string{
		{""}, {"all", s.fingerprints[0]}, {"SHA256:short"}, {"MD5:bad"}, {s.fingerprints[0] + "="},
	}
	for _, keys := range invalid {
		_, err := Normalize(keys)
		s.Error(err)
	}
	normalized, err = Normalize([]string{"all"})
	s.NoError(err)
	s.Nil(normalized)
	_, err = New(s.source, nil)
	s.Error(err, "an empty filter must never become unrestricted")
}

func (s *FilterSuite) TestCertificateIdentityUsesTheSelectedPrivateKey() {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	s.Require().NoError(err)
	key, err := ssh.NewPublicKey(public)
	s.Require().NoError(err)
	authority, err := ssh.NewSignerFromKey(private)
	s.Require().NoError(err)
	certificate := &ssh.Certificate{
		Key:         key,
		CertType:    ssh.UserCert,
		ValidBefore: ssh.CertTimeInfinity,
	}
	s.Require().NoError(certificate.SignCert(rand.Reader, authority))
	s.Require().NoError(s.source.Add(agent.AddedKey{PrivateKey: private, Certificate: certificate}))
	filtered, err := New(s.source, []string{ssh.FingerprintSHA256(key)})
	s.Require().NoError(err)
	client := s.wire(filtered)
	keys, err := client.List()
	s.Require().NoError(err)
	s.Len(keys, 1)
	signature, err := client.Sign(certificate, []byte("certificate"))
	s.Require().NoError(err)
	s.NoError(key.Verify([]byte("certificate"), signature))
}

func (s *FilterSuite) wire(filtered *Filter) agent.ExtendedAgent {
	local, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = server.Close() }()
		_ = agent.ServeAgent(filtered, server)
	}()
	s.T().Cleanup(func() { _ = local.Close(); <-done })
	return agent.NewClient(local)
}
