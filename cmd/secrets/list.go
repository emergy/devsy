package secrets

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/devsy-org/devsy/cmd/flags"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/output"
	"github.com/devsy-org/devsy/pkg/secrets"
	"github.com/devsy-org/devsy/pkg/table"
	"github.com/spf13/cobra"
)

type ListCmd struct {
	*flags.GlobalFlags
	Attached bool
}

func NewListCmd(flags *flags.GlobalFlags) *cobra.Command {
	cmd := &ListCmd{
		GlobalFlags: flags,
	}
	listCmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List secrets in the active context",
		Args:    cobra.NoArgs,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			return cmd.Run(cobraCmd.Context())
		},
	}

	listCmd.Flags().
		BoolVar(&cmd.Attached, "attached", false, "List attached local and external references with delivery settings")
	return listCmd
}

type secretEntry struct {
	Name         string                     `json:"name"`
	Context      string                     `json:"context"`
	Backend      string                     `json:"backend,omitempty"`
	Created      string                     `json:"created,omitempty"`
	LastUsed     string                     `json:"lastUsed,omitempty"`
	Availability secrets.SecretAvailability `json:"availability"`
	ReasonCode   string                     `json:"reasonCode,omitempty"`
	Attached     bool                       `json:"attached"`
	Type         string                     `json:"type,omitempty"`
	Target       string                     `json:"target,omitempty"`
}

func (cmd *ListCmd) Run(_ context.Context) error {
	devsyConfig, err := config.LoadConfig(cmd.Context, cmd.Provider)
	if err != nil {
		return err
	}
	contextName := devsyConfig.DefaultContext
	store, err := secrets.NewSecretStoreForConfig(devsyConfig)
	if err != nil {
		return err
	}
	entries, err := requestedListEntries(devsyConfig, store, contextName, cmd.Attached)
	if err != nil {
		return err
	}

	mode, err := output.ResolveMode(cmd.ResultFormat)
	if err != nil {
		return err
	}

	switch mode {
	case output.ModePlain:
		renderPlain(entries)
	case output.ModeJSON:
		return renderJSON(entries)
	}

	return nil
}

func listEntries(
	devsyConfig *config.Config,
	store interface {
		Inspect(string) ([]secrets.SecretInspection, error)
	},
	contextName string,
) ([]secretEntry, error) {
	all, err := store.Inspect(contextName)
	if err != nil {
		return nil, err
	}
	var attachedNames []string
	if ctxConfig := devsyConfig.Contexts[contextName]; ctxConfig != nil {
		attachedNames = ctxConfig.Secrets
	}
	entries := make([]secretEntry, 0, len(all))
	for _, inspection := range all {
		m := inspection.Meta
		if !m.Sensitive() {
			continue
		}
		entries = append(entries, secretEntry{
			Name:         m.Name,
			Context:      m.Context,
			Backend:      string(m.Backend),
			Created:      formatTime(m.Created),
			LastUsed:     formatTime(m.LastUsed),
			Availability: inspection.Availability,
			ReasonCode:   inspection.ReasonCode,
			Attached:     secrets.BindingIndex(attachedNames, m.Name) >= 0,
		})
	}
	return appendBindingDetails(entries, attachedNames, contextName, false)
}

func renderPlain(entries []secretEntry) {
	tableEntries := [][]string{}
	for _, e := range entries {
		tableEntries = append(tableEntries, []string{
			e.Name,
			e.Backend,
			e.Created,
			e.LastUsed,
			availabilityLabel(e.Availability),
			fmt.Sprint(e.Attached),
			e.Type, e.Target,
		})
	}
	table.Print(
		[]string{"Name", "Backend", "Created", "Last Used", "Status", "Attached", "Type", "Target"},
		tableEntries,
	)
}

func renderJSON(entries []secretEntry) error {
	out, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}

	//nolint:forbidigo // list --result-format json prints structured data to stdout.
	fmt.Print(string(out))
	return nil
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func availabilityLabel(state secrets.SecretAvailability) string {
	switch state {
	case secrets.SecretAvailable:
		return "Available"
	case secrets.SecretLocked:
		return "Locked"
	case secrets.SecretMissing:
		return "Missing"
	case secrets.SecretBackendUnavailable:
		return "Backend unavailable"
	default:
		return "Unknown"
	}
}

func appendBindingDetails(
	entries []secretEntry,
	values []string,
	contextName string,
	includeExternal bool,
) ([]secretEntry, error) {
	for _, value := range values {
		binding, err := secrets.ParseBinding(value)
		if err != nil {
			return nil, fmt.Errorf("invalid attached secret %q: %w", value, err)
		}
		if binding.Ref.Source == secrets.LocalSourceName {
			annotateLocalBinding(entries, binding)
			continue
		}
		if !includeExternal {
			continue
		}
		entries = append(entries, secretEntry{
			Name: binding.Ref.String(), Context: contextName, Backend: binding.Ref.Type,
			Availability: secrets.SecretStateUnknown, ReasonCode: "external_source_not_inspected",
			Attached: true, Type: binding.DeliveryType(), Target: binding.Target,
		})
	}
	return entries, nil
}

func annotateLocalBinding(entries []secretEntry, binding secrets.Binding) {
	for i := range entries {
		if entries[i].Name == binding.Ref.Name {
			entries[i].Type, entries[i].Target = binding.DeliveryType(), binding.Target
		}
	}
}

func attachedEntries(
	entries []secretEntry,
	cfg *config.Config,
	contextName string,
) ([]secretEntry, error) {
	attached := make([]secretEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Attached {
			attached = append(attached, entry)
		}
	}
	ctx := cfg.Contexts[contextName]
	if ctx == nil {
		return attached, nil
	}
	return appendBindingDetails(attached, ctx.Secrets, contextName, true)
}

func requestedListEntries(
	cfg *config.Config,
	store interface {
		Inspect(string) ([]secrets.SecretInspection, error)
	},
	contextName string,
	onlyAttached bool,
) ([]secretEntry, error) {
	entries, err := listEntries(cfg, store, contextName)
	if err != nil || !onlyAttached {
		return entries, err
	}
	return attachedEntries(entries, cfg, contextName)
}
