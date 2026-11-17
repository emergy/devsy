package ssh

import (
	"strings"
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/stretchr/testify/suite"
)

type ContextSSHTestSuite struct {
	suite.Suite
	fixture *ownerFixture
}

func TestContextSSHTestSuite(t *testing.T) { suite.Run(t, new(ContextSSHTestSuite)) }

func (s *ContextSSHTestSuite) SetupTest() { s.fixture = newOwnerFixture(s.T()) }

func (s *ContextSSHTestSuite) TestSameProjectInDockerAndKubernetesSurvivesRecreationAndDeletion() {
	local := s.owner("local", "docker-old")
	remote := s.owner("k3s-awx-cluster", "pod-old")
	s.Require().NoError(s.configure(local, "local-user"))
	s.Require().NoError(s.configure(remote, "remote-user"))
	local.UID = "docker-new"
	remote.UID = "pod-new"
	s.Require().NoError(s.configure(local, "local-new-user"))
	s.Require().NoError(s.configure(remote, "remote-new-user"))
	content := s.fixture.read()
	for _, owner := range []Owner{local, remote} {
		host := config.SSHHost(owner.Workspace, owner.Context)
		s.Equal(1, strings.Count(content, MarkerStartPrefix+host))
		s.Contains(content, "Host "+config.SSHHost("editor", owner.Context)+" "+host)
		user, err := GetUser(owner.Workspace, owner.Context, s.fixture.cfgPath, "")
		s.Require().NoError(err)
		expectedUser := "remote-new-user"
		if owner.Context == "local" {
			expectedUser = "local-new-user"
		}
		s.Equal(expectedUser, user)
	}
	s.Require().NoError(RemoveFromConfigForOwner(local, ownTestWorkspace, s.fixture.cfgPath, ""))
	s.NotContains(s.fixture.read(), "myws.local.devsy")
	s.Contains(s.fixture.read(), "myws.k3s-awx-cluster.devsy")
}

func (s *ContextSSHTestSuite) TestStableOwnerIncludesHomeContextAndNameButNotUID() {
	owner := s.owner("local", "old")
	changed := owner
	changed.UID = "new"
	s.Equal(owner.Line(), changed.Line())
	changed.Home = s.fixture.homeB
	s.NotEqual(owner.Line(), changed.Line())
	changed = owner
	changed.Context = "k3s"
	s.NotEqual(owner.Line(), changed.Line())
	changed = owner
	changed.Workspace = "another"
	s.NotEqual(owner.Line(), changed.Line())
}

func (s *ContextSSHTestSuite) TestMigratesOldUIDRecordAndLeavesOtherContextUntouched() {
	remote := s.owner("k3s", "new-uid")
	old := remote
	old.UID = "lost-old-uid"
	legacy := s.legacyBlock(old, old.hash(legacyOwnerHashDomain, old.UID))
	s.fixture.write(legacy + "\nHost keep\n  User keep\n")
	local := s.owner("local", "docker")
	s.Require().NoError(s.configure(local, "dev"))
	s.Contains(s.fixture.read(), legacy)
	s.Require().NoError(s.configure(remote, "dev"))
	s.NotContains(s.fixture.read(), MarkerStartPrefix+"myws.devsy\n")
	s.Contains(s.fixture.read(), remote.Line())
	s.Contains(s.fixture.read(), "myws.local.devsy")
	s.Contains(s.fixture.read(), "myws.k3s.devsy")
	s.Contains(s.fixture.read(), "Host keep\n  User keep")
}

func (s *ContextSSHTestSuite) TestMigratesUserReportedDefaultHomeProxyAfterUIDChange() {
	owner := s.owner("k3s-awx-cluster", "k3s-awx-cl-c9bcd")
	home, err := config.DefaultPathManager().ConfigDir()
	s.Require().NoError(err)
	owner.Home = home
	block := s.legacyBlock(owner, "3d92562116d77e82c3a4432b1387d788")
	block = strings.ReplaceAll(block, " --home \""+home+"\"", "")
	s.fixture.write(block)
	user, err := GetUser(ownTestWorkspace, owner.Context, s.fixture.cfgPath, "")
	s.Require().NoError(err)
	s.Equal(ownTestUser, user)
	s.Require().NoError(ConfigureSSHConfig(SSHConfigParams{
		SSHConfigPath: s.fixture.cfgPath, Context: owner.Context,
		Workspace: ownTestWorkspace, User: ownTestUser, Owner: owner,
	}))
	s.NotContains(s.fixture.read(), "3d92562116d77e82c3a4432b1387d788")
	s.Contains(s.fixture.read(), "Host myws.k3s-awx-cluster.devsy")
}

func (s *ContextSSHTestSuite) TestLegacyCustomHomeCannotClaimDefaultHomeProxy() {
	owner := s.owner("k3s", "new")
	legacy := s.legacyBlock(owner, strings.Repeat("a", ownerHashLength))
	legacy = strings.ReplaceAll(legacy, " --home \""+owner.Home+"\"", "")
	s.fixture.write(legacy)
	s.Require().NoError(s.configure(owner, "dev"))
	s.Contains(s.fixture.read(), legacy)
}

func (s *ContextSSHTestSuite) TestForeignStableOrUnknownRecordIsNeverMigratedThroughProxy() {
	owner := s.owner("local", "new")
	for _, recorded := range []string{"v2 " + strings.Repeat("a", ownerHashLength), "v99 " + owner.Hash(), "invalid"} {
		s.Run(recorded, func() {
			block := s.legacyBlock(owner, recorded)
			s.fixture.write(block)
			s.Require().NoError(s.configure(owner, "dev"))
			s.Contains(s.fixture.read(), block)
		})
	}
}

func (s *ContextSSHTestSuite) TestAliasEditUpgradesLegacyOwnerRecord() {
	owner := s.owner("default", "current")
	s.Require().NoError(s.configure(owner, "dev"))
	old := owner
	old.UID = "previous"
	s.fixture.write(
		strings.Replace(
			s.fixture.read(),
			owner.Line(),
			OwnerLinePrefix+old.hash(legacyOwnerHashDomain, old.UID),
			1,
		),
	)
	updated, err := ReplaceHostAliasesForOwner(AliasReplacement{
		ConfigPath:    s.fixture.cfgPath,
		CanonicalHost: config.SSHHost(owner.Workspace, owner.Context),
		PreferredHost: config.SSHHost("next", owner.Context),
	}, owner, nil)
	s.Require().NoError(err)
	s.True(updated)
	s.Contains(s.fixture.read(), owner.Line())
	s.Equal(1, strings.Count(s.fixture.read(), OwnerLinePrefix))
}

func (s *ContextSSHTestSuite) TestLocalAndRemoteUserLookupDoesNotCrossContexts() {
	s.Require().NoError(s.configure(s.owner("local", "one"), "local-user"))
	user, err := GetUser(ownTestWorkspace, "k3s", s.fixture.cfgPath, "")
	s.Require().NoError(err)
	s.Equal("root", user)
}

func (s *ContextSSHTestSuite) owner(contextName, uid string) Owner {
	return Owner{Home: s.fixture.homeA, Context: contextName, Workspace: ownTestWorkspace, UID: uid}
}

func (s *ContextSSHTestSuite) configure(owner Owner, user string) error {
	return ConfigureSSHConfig(SSHConfigParams{
		SSHConfigPath: s.fixture.cfgPath, Context: owner.Context, Workspace: owner.Workspace,
		User: user, Owner: owner, DevsyHome: owner.Home,
		PreferredHost: config.SSHHost("editor", owner.Context),
	})
}

func (s *ContextSSHTestSuite) legacyBlock(owner Owner, recorded string) string {
	block := s.fixture.legacyBlock(addHostParams{context: owner.Context, devsyHome: owner.Home})
	block = strings.ReplaceAll(block, ownTestHost, "myws.devsy")
	return strings.Replace(
		block,
		MarkerStartPrefix+"myws.devsy\n",
		MarkerStartPrefix+"myws.devsy\n"+OwnerLinePrefix+recorded+"\n",
		1,
	)
}
