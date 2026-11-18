package agentfilter

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	contextSelectionTest = "context"
	allSelectionTest     = "all"
)

func TestContextRequestMustBeUsedAlone(t *testing.T) {
	require.NoError(t, ValidateSelection([]string{contextSelectionTest}))
	require.NoError(t, ValidateSelection([]string{allSelectionTest}))
	require.Error(t, ValidateSelection([]string{contextSelectionTest, allSelectionTest}))
	_, err := Normalize([]string{contextSelectionTest})
	require.Error(t, err, "a context default cannot refer back to itself")
}
