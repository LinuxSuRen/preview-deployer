package service

import "testing"

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"LinuxSuRen/Preview-Deployer": "linuxsuren-preview-deployer",
		"foo/bar__baz":                "foo-bar-baz",
		"a b":                         "a-b",
	}
	for in, want := range cases {
		if got := SanitizeName(in); got != want {
			t.Errorf("SanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
}
