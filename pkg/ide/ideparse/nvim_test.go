package ideparse

import "testing"

func TestNvimOptions(t *testing.T) {
	opts, err := GetIDEOptions("nvim")
	if err != nil {
		t.Fatal(err)
	}
	values, err := ParseOptions(
		[]string{"VERSION=v0.11.5", "BINARY=/usr/bin/nvim", "LOCAL_BINARY=nvim"},
		opts,
	)
	if err != nil || values["BINARY"].Value != "/usr/bin/nvim" {
		t.Fatalf("parse Neovim options: %v, %v", values, err)
	}
	for _, version := range []string{"../../other", "v0.9.5", "stable; echo bad"} {
		if _, err = ParseOptions([]string{"VERSION=" + version}, opts); err == nil {
			t.Errorf("invalid VERSION accepted: %q", version)
		}
	}
}
