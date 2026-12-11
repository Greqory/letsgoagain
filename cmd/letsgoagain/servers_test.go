package main

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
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

func TestDiscoverLeavesOutKnownServers(t *testing.T) {
	proc, dir := t.TempDir(), t.TempDir()
	serve := func(pid int, port string) {
		p := filepath.Join(proc, strconv.Itoa(pid))
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"cmdline": "opencode\x00serve\x00--port\x00" + port + "\x00",
			"environ": "OPENCODE_PASSWORD=pw\x00XDG_DATA_HOME=/data\x00",
			"stat":    strconv.Itoa(pid) + " (opencode) S 1 1",
		}
		for name, s := range files {
			if err := os.WriteFile(filepath.Join(p, name), []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	serve(10, "49374") // the shared service's port, as in service.json
	serve(11, "4096")  // a --server
	serve(12, "42379") // T3 Code's
	svc := filepath.Join(dir, "service.json")
	if err := os.WriteFile(svc, []byte(`{"url":"http://127.0.0.1:49374","password":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	o := serverOpts{urls: urlList{"http://localhost:4096"}, passwordFile: "/pw"}
	srcs := o.discover(proc, svc, "/data")()
	if len(srcs) != 1 || srcs[0].Name != "opencode@127.0.0.1:42379" || srcs[0].PID != 12 || !srcs[0].NoVersion {
		t.Fatalf("sources %+v", srcs)
	}
	if _, err := srcs[0].Connect(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(proc, "12")); err != nil {
		t.Fatal(err)
	}
	if _, err := srcs[0].Connect(); err == nil {
		t.Fatal("connected to a process that is gone")
	}

	o.noDiscover = true
	if o.discover(proc, svc, "/data") != nil || !strings.HasSuffix(strings.Join(o.flags(), " "), "--no-discover") {
		t.Fatalf("--no-discover: %v", o.flags())
	}
}

func TestLocalPort(t *testing.T) {
	for raw, want := range map[string]string{
		"http://127.0.0.1:4096":   "4096",
		"http://localhost:4096":   "4096",
		"http://[::1]:4096":       "4096",
		"http://0.0.0.0:4096":     "4096",
		"http://192.168.1.2:4096": "",
		"http://example.com:4096": "",
		"::":                      "",
	} {
		if got := localPort(raw); got != want {
			t.Errorf("%s: %q", raw, got)
		}
	}
}
