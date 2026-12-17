package service

import "testing"

func TestMatchesNoProxy(t *testing.T) {
	list := []string{"localhost", ".internal.example.com", "192.168.122.0/24", "*eval"}
	cases := map[string]bool{
		"localhost":                 true,
		"api.localhost":             true,
		"host.internal.example.com": true,
		"internal.example.com":      true,
		"192.168.122.5":             true,
		"192.168.123.5":             false,
		"api.github.com":            false,
	}
	for host, want := range cases {
		if got := matchesNoProxy(host, list); got != want {
			t.Fatalf("matchesNoProxy(%q) = %v, want %v", host, got, want)
		}
	}
	if !matchesNoProxy("anything", []string{"*"}) {
		t.Fatal("* must match everything")
	}
}

func TestOutboundProxyHostHidesCredentials(t *testing.T) {
	if got := OutboundProxyHost("http://user:secret@proxy.lan:3128"); got != "http://***@proxy.lan:3128" {
		t.Fatalf("masked proxy = %q", got)
	}
	if got := OutboundProxyHost("http://proxy.lan:3128"); got != "http://proxy.lan:3128" {
		t.Fatalf("plain proxy = %q", got)
	}
	if got := OutboundProxyHost(""); got != "" {
		t.Fatalf("empty = %q", got)
	}
}

func TestApplyOutboundProxyValidatesScheme(t *testing.T) {
	if _, err := applyOutboundProxy("proxy.lan:3128", ""); err == nil {
		t.Fatal("a scheme-less address must be rejected")
	}
	if _, err := applyOutboundProxy("ftp://proxy.lan:3128", ""); err == nil {
		t.Fatal("an unsupported scheme must be rejected")
	}
	if _, err := applyOutboundProxy("http://proxy.lan:3128", "localhost"); err != nil {
		t.Fatalf("valid proxy rejected: %v", err)
	}
	currentProxy.Store(nil)
}

func TestSourceErrorReason(t *testing.T) {
	reason, transient := SourceErrorReason(&sourceError{reason: "源码包下载超时或网络不可达", transient: true})
	if !transient || reason == "" {
		t.Fatalf("transient classification lost: %q %v", reason, transient)
	}
	reason, transient = SourceErrorReason(&sourceError{reason: "仓库或提交不存在（检查 ref 与访问权限）", transient: false})
	if transient || reason == "" {
		t.Fatalf("permanent classification lost: %q %v", reason, transient)
	}
	reason, transient = SourceErrorReason(errUnknown)
	if !transient || reason == "" {
		t.Fatalf("unknown errors should be retryable: %q %v", reason, transient)
	}
}

type unknownErr struct{}

func (unknownErr) Error() string { return "boom" }

var errUnknown = unknownErr{}
