package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/stretchr/testify/require"
)

type syncDeleteClient struct {
	*preResolvedDeleteClient
	daemonCtx context.Context
}

func (c *syncDeleteClient) Delete(ctx context.Context, options client.DeleteOptions) error {
	if c.daemonCtx.Err() == nil {
		return fmt.Errorf("sync daemon was not stopped before deleting resources")
	}
	return c.preResolvedDeleteClient.Delete(ctx, options)
}

func TestDeleteStopsSyncDaemonBeforeResources(t *testing.T) {
	setupTestPathManager(t)
	dir, err := provider.GetWorkspaceDir(testDefaultContext, chosen)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := workspacesync.NewDaemon(filepath.Join(dir, "sync"), workspacesync.Status{}, cancel)
	require.NoError(t, err)
	done := make(chan struct{})
	go func() { <-ctx.Done(); d.Close(); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("sync daemon leaked")
		}
	})
	fake := &syncDeleteClient{
		preResolvedDeleteClient: &preResolvedDeleteClient{
			workspaceID: chosen,
			config:      &provider.Workspace{ID: chosen, Context: testDefaultContext},
		},
		daemonCtx: ctx,
	}
	_, err = Delete(t.Context(), DeleteOptions{
		DevsyConfig: &config.Config{
			DefaultContext: testDefaultContext,
			Contexts:       map[string]*config.ContextConfig{testDefaultContext: {}},
		},
		Client: fake, Force: true,
	})
	require.NoError(t, err)
	require.True(t, fake.deleted)
}
