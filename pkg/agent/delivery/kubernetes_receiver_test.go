package delivery

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/devsy-org/devsy/pkg/driver"
	"github.com/stretchr/testify/require"
)

func TestKubernetesDeliveryPreservesReceiverDiagnostics(t *testing.T) {
	want := errors.New("receiver exited")
	calls := 0
	d := &KubernetesDelivery{
		Exec: func(_ context.Context, _ []string, streams driver.Streams) error {
			calls++
			if streams.Stdin == nil {
				return nil
			}
			require.NotNil(t, streams.Stderr, "staging errors must be observable")
			_, err := io.WriteString(streams.Stderr, "cannot open staging destination")
			require.NoError(t, err)
			return want
		},
	}
	err := d.execStreamOnce(t.Context(), "/tmp/agent", strings.NewReader("agent bytes"), true)
	require.ErrorIs(t, err, want)
	require.ErrorContains(t, err, "cannot open staging destination")
	require.Equal(t, 2, calls, "failed stage must also attempt cleanup")
}

func TestKubernetesCleanupUsesValidExecStreams(t *testing.T) {
	called := false
	d := &KubernetesDelivery{
		Exec: func(ctx context.Context, argv []string, streams driver.Streams) error {
			called = true
			require.NoError(t, ctx.Err())
			require.Contains(t, strings.Join(argv, " "), "rm -f")
			require.NotNil(t, streams.Stderr, "Kubernetes rejects exec without any stream")
			return nil
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d.cleanupStagedBinary(ctx, "/tmp/staged-agent")
	require.True(t, called)
}
