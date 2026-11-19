package secrets

import (
	"fmt"
	"strings"
)

// Binding stores a secret reference and delivery options, never its value.
// Bare references retain the original environment delivery behavior.
type Binding struct {
	Ref    SecretRef
	Mount  bool
	Target string
}

func ParseBinding(value string) (Binding, error) {
	parts := strings.Split(value, ",")
	ref, err := ParseRef(parts[0])
	if err != nil {
		return Binding{}, err
	}
	binding := Binding{Ref: ref, Target: ref.Name}
	for _, option := range parts[1:] {
		key, value, ok := strings.Cut(option, "=")
		if !ok {
			return Binding{}, fmt.Errorf("invalid secret option %q, expected key=value", option)
		}
		if err := binding.ApplyOption(key, value); err != nil {
			return Binding{}, err
		}
	}
	if err := binding.Validate(); err != nil {
		return Binding{}, err
	}
	return binding, nil
}

func (b *Binding) ApplyOption(key, value string) error {
	switch key {
	case "type":
		switch value {
		case string(KindEnv):
			b.Mount = false
		case "mount":
			b.Mount = true
		default:
			return fmt.Errorf("invalid secret type %q, expected env or mount", value)
		}
	case "target":
		if value == "" {
			return fmt.Errorf("secret option target must not be empty")
		}
		b.Target = value
	default:
		return fmt.Errorf("invalid secret option %q, expected type or target", key)
	}
	return nil
}

func (b Binding) Validate() error {
	if b.Target == "" {
		return fmt.Errorf("secret option target must not be empty")
	}
	if b.Mount &&
		(b.Target == "." || b.Target == ".." || strings.ContainsAny(b.Target, "/\\\x00\r\n=,")) {
		return fmt.Errorf(
			"invalid secret mount target %q: must be a plain filename under /run/secrets",
			b.Target,
		)
	}
	return nil
}

func (b Binding) String() string {
	value := b.Ref.String()
	if b.Mount {
		value += ",type=mount"
	}
	if b.Target != b.Ref.Name {
		value += ",target=" + b.Target
	}
	return value
}

func (b Binding) DeliveryType() string {
	if b.Mount {
		return "mount"
	}
	return string(KindEnv)
}

// BindingRef extracts identity without weakening the plain reference parser.
func BindingRef(value string) (SecretRef, error) {
	binding, err := ParseBinding(value)
	return binding.Ref, err
}

// BindingIndex compares identities so detach/delete also find parameterized bindings.
func BindingIndex(values []string, reference string) int {
	ref, err := ParseRef(reference)
	if err != nil {
		return -1
	}
	for i, value := range values {
		bound, err := BindingRef(value)
		if err == nil && bound.String() == ref.String() {
			return i
		}
	}
	return -1
}

// ValidateBindingTargets catches duplicate destinations before saving a context.
func ValidateBindingTargets(values []string) error {
	targets := map[string]string{}
	for _, value := range values {
		binding, err := ParseBinding(value)
		if err != nil {
			return err
		}
		key := binding.DeliveryType() + ":" + binding.Target
		if previous, ok := targets[key]; ok {
			return fmt.Errorf(
				"secrets %q and %q both use %s target %q",
				previous,
				binding.Ref.String(),
				binding.DeliveryType(),
				binding.Target,
			)
		}
		targets[key] = binding.Ref.String()
	}
	return nil
}
