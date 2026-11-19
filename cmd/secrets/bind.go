package secrets

import (
	"context"
	"fmt"
	"slices"

	"github.com/devsy-org/devsy/cmd/flags"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/log"
	"github.com/devsy-org/devsy/pkg/secrets"
	"github.com/spf13/cobra"
)

type AttachCmd struct {
	*flags.GlobalFlags
	Type   string
	Target string
}

func NewAttachCmd(flags *flags.GlobalFlags) *cobra.Command {
	cmd := &AttachCmd{GlobalFlags: flags}
	attachCmd := &cobra.Command{
		Use:   "attach NAME",
		Short: "Bind a secret reference to the active context",
		Args:  cobra.ExactArgs(1),
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			if err := validateAttachFlags(cobraCmd); err != nil {
				return err
			}
			return cmd.Run(cobraCmd.Context(), args[0])
		},
	}

	attachCmd.Flags().StringVar(&cmd.Type, "type", "", "Secret delivery: env (default) or mount")
	attachCmd.Flags().
		StringVar(&cmd.Target, "target", "", "Environment variable name or filename under /run/secrets")
	return attachCmd
}

func verifyLocalSensitive(devsyConfig *config.Config, contextName, name string) error {
	store, err := secrets.NewSecretStoreForConfig(devsyConfig)
	if err != nil {
		return err
	}
	meta, err := store.Meta(contextName, name)
	if err != nil {
		return fmt.Errorf("cannot attach secret %q: %w", name, err)
	}
	if !meta.Sensitive() {
		return fmt.Errorf("%q is an environment variable; use \"devsy env\"", name)
	}
	return nil
}

func verifySecretReference(
	ctx context.Context,
	devsyConfig *config.Config,
	ref secrets.SecretRef,
) error {
	if ref.Source == secrets.LocalSourceName &&
		(ref.Type == "" || ref.Type == secrets.LocalSourceName) {
		return verifyLocalSensitive(devsyConfig, devsyConfig.DefaultContext, ref.Name)
	}
	resolver, err := secrets.NewResolverForConfig(devsyConfig)
	if err != nil {
		return err
	}
	resolved, err := resolver.Resolve(ctx, ref)
	if err != nil {
		return fmt.Errorf("cannot attach secret %q: %w", ref.String(), err)
	}
	if !resolved.Sensitive {
		return fmt.Errorf("%q is not a sensitive secret", ref.String())
	}
	return nil
}

func rejectEnvVarConflict(
	devsyConfig *config.Config,
	contextName string,
	ref secrets.SecretRef,
) error {
	if ref.Source != secrets.LocalSourceName {
		return nil
	}
	current := devsyConfig.Contexts[contextName]
	if current != nil && slices.Contains(current.EnvVars, ref.Name) {
		return fmt.Errorf(
			"%q is attached as an environment variable; detach it before attaching it as a secret",
			ref.Name,
		)
	}
	return nil
}

func (cmd *AttachCmd) Run(ctx context.Context, name string) error {
	binding, err := cmd.requestedBinding(name)
	if err != nil {
		return err
	}
	ref := binding.Ref
	canonical := binding.String()

	unlock, err := config.LockConfig()
	if err != nil {
		return err
	}
	defer unlock()
	devsyConfig, err := config.LoadConfig(cmd.Context, "")
	if err != nil {
		return err
	}
	contextName := devsyConfig.DefaultContext

	if err := rejectEnvVarConflict(devsyConfig, contextName, ref); err != nil {
		return err
	}
	if err := verifySecretReference(ctx, devsyConfig, ref); err != nil {
		return err
	}
	return attachToContext(devsyConfig, contextName, canonical)
}

// attachToContext saves one delivery binding per reference. Identical bindings
// are a no-op; changing type or target replaces the prior settings.
func attachToContext(devsyConfig *config.Config, contextName, canonical string) error {
	ctxConfig := devsyConfig.Contexts[contextName]
	if ctxConfig == nil {
		return fmt.Errorf("context %q doesn't exist", contextName)
	}
	binding, err := secrets.ParseBinding(canonical)
	if err != nil {
		return err
	}
	idx := secrets.BindingIndex(ctxConfig.Secrets, binding.Ref.String())
	if idx >= 0 && ctxConfig.Secrets[idx] == canonical {
		log.Infof("secret %q already attached to context %q", canonical, contextName)
		return nil
	}
	previous := ctxConfig.Secrets
	next := slices.Clone(previous)
	if idx >= 0 {
		next[idx] = canonical
	} else {
		next = append(next, canonical)
	}
	if err := secrets.ValidateBindingTargets(next); err != nil {
		return err
	}
	ctxConfig.Secrets = next

	if err := config.SaveConfig(devsyConfig); err != nil {
		ctxConfig.Secrets = previous
		return fmt.Errorf("save config: %w", err)
	}

	log.Infof("secret %q attached to context %q", canonical, contextName)
	return nil
}

type DetachCmd struct {
	*flags.GlobalFlags
}

func NewDetachCmd(flags *flags.GlobalFlags) *cobra.Command {
	cmd := &DetachCmd{GlobalFlags: flags}
	detachCmd := &cobra.Command{
		Use:   "detach NAME",
		Short: "Unbind a secret reference from the active context",
		Args:  cobra.ExactArgs(1),
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			return cmd.Run(cobraCmd.Context(), args[0])
		},
	}

	return detachCmd
}

func (cmd *DetachCmd) Run(_ context.Context, name string) error {
	ref, err := secrets.ParseRef(name)
	if err != nil {
		return err
	}
	canonical := ref.String()
	unlock, err := config.LockConfig()
	if err != nil {
		return err
	}
	defer unlock()
	devsyConfig, err := config.LoadConfig(cmd.Context, "")
	if err != nil {
		return err
	}
	contextName := devsyConfig.DefaultContext

	ctxConfig := devsyConfig.Contexts[contextName]
	if ctxConfig == nil {
		return fmt.Errorf("context %q doesn't exist", contextName)
	}

	idx := secrets.BindingIndex(ctxConfig.Secrets, canonical)
	if idx < 0 {
		log.Infof("secret %q is not attached to context %q", canonical, contextName)
		return nil
	}
	ctxConfig.Secrets = slices.Delete(ctxConfig.Secrets, idx, idx+1)

	if err := config.SaveConfig(devsyConfig); err != nil {
		return fmt.Errorf("save config: %w", err)
	}

	log.Infof("secret %q detached from context %q", canonical, contextName)
	return nil
}

func (cmd *AttachCmd) requestedBinding(value string) (secrets.Binding, error) {
	binding, err := secrets.ParseBinding(value)
	if err != nil {
		return binding, err
	}
	if cmd.Type != "" {
		if err := binding.ApplyOption("type", cmd.Type); err != nil {
			return binding, err
		}
	}
	if cmd.Target != "" {
		binding.Target = cmd.Target
	}
	return binding, binding.Validate()
}

func validateAttachFlags(cmd *cobra.Command) error {
	for _, name := range []string{"type", "target"} {
		flag := cmd.Flags().Lookup(name)
		if flag.Changed && flag.Value.String() == "" {
			return fmt.Errorf("--%s must not be empty", name)
		}
	}
	return nil
}
