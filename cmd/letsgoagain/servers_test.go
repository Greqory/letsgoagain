package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parseServers(t *testing.T, args ...string) (serverOpts, error) {
	t.Helper()
	var o serverOpts
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	o.register(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return o, o.validate()
}

func TestServerFlags(t *testing.T) {
	pw := "/home/me/.config/letsgoagain/server-password"
	o, err := parseServers(t, "--server", "http://127.0.0.1:4096", "--server", "http://127.0.0.1:5000", "--server-password-file", pw)
	if err != nil || len(o.urls) != 2 {
		t.Fatalf("%+v, %v", o, err)
	}
	if got := strings.Join(o.flags(), " "); got != "--server http://127.0.0.1:4096 --server http://127.0.0.1:5000 --server-password-file "+pw {
		t.Fatalf("flags %q", got)
	}
	srcs := o.sources("/nonexistent/service.json")
	if len(srcs) != 3 || srcs[0].Name != "service" || srcs[1].Name != "127.0.0.1:4096" || srcs[0].NoVersion || !srcs[1].NoVersion {
		t.Fatalf("sources %+v", srcs)
	}

	for name, args := range map[string][]string{
		"no password file": {"--server", "http://127.0.0.1:4096"},
		"not a URL":        {"--server", "127.0.0.1:4096", "--server-password-file", pw},
		"relative file":    {"--server", "http://127.0.0.1:4096", "--server-password-file", "pw"},
	} {
		if _, err := parseServers(t, args...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if o, err := parseServers(t); err != nil || len(o.sources("x")) != 1 || len(o.flags()) != 0 {
		t.Errorf("no extra servers: %+v, %v", o, err)
	}
}

func TestServerPasswordIsReadFreshAndNeverInErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "pw")
	o := serverOpts{urls: urlList{"http://127.0.0.1:4096"}, passwordFile: file}
	connect := o.sources("x")[1].Connect
	if _, err := connect(); err == nil {
		t.Fatal("missing password file accepted")
	}
	if err := os.WriteFile(file, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := connect(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := connect(); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("readable by others: %v", err)
	}
}
