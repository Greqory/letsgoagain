package opencode

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeProc writes a process into a /proc-like tree; a nil env leaves environ out (another user's).
func fakeProc(t *testing.T, root string, pid, ppid int, comm string, argv []string, env map[string]string) {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("cmdline", strings.Join(argv, "\x00")+"\x00")
	write("comm", comm+"\n")
	write("stat", strconv.Itoa(pid)+" ("+comm+") S "+strconv.Itoa(ppid)+" 1 1 0 -1")
	if env != nil {
		var kv []string
		for k, v := range env {
			kv = append(kv, k+"="+v)
		}
		write("environ", strings.Join(kv, "\x00")+"\x00")
	}
}

func TestDiscover(t *testing.T) {
	proc := t.TempDir()
	data := "/home/me/.local/share"
	mine := func(extra ...string) map[string]string {
		env := map[string]string{"HOME": "/home/me", "PATH": "/usr/bin"}
		for i := 0; i+1 < len(extra); i += 2 {
			env[extra[i]] = extra[i+1]
		}
		return env
	}
	fakeProc(t, proc, 1, 0, "systemd", []string{"/usr/lib/systemd/systemd"}, nil)
	fakeProc(t, proc, 50, 1, "t3code", []string{"/tmp/.mount_T3/t3code", "--input-type=module"}, mine())
	// T3 Code's private server (seen 2026-12-11): flags with "=", the password in OPENCODE_PASSWORD
	// while OPENCODE_SERVER_PASSWORD holds an inherited, different one.
	fakeProc(t, proc, 100, 50, "opencode", []string{"/home/me/.opencode/bin/opencode", "serve", "--hostname=127.0.0.1", "--port=42379"},
		mine("OPENCODE_PASSWORD", "t3pw", "OPENCODE_SERVER_PASSWORD", "inherited", "XDG_DATA_HOME", "/home/me/.local/share/"))
	// A systemd unit's server on all interfaces, password in OPENCODE_SERVER_PASSWORD.
	fakeProc(t, proc, 101, 1, "opencode", []string{"/home/me/.opencode/bin/opencode", "serve", "--hostname", "0.0.0.0", "--port", "4096"},
		mine("OPENCODE_SERVER_PASSWORD", "unitpw"))
	fakeProc(t, proc, 102, 1, "opencode", []string{"/home/me/.opencode/bin/opencode", "serve", "--service"}, mine("OPENCODE_PASSWORD", "x"))
	fakeProc(t, proc, 103, 1, "opencode", []string{"opencode", "serve", "--port", "5000"}, mine()) // random password
	fakeProc(t, proc, 104, 1, "opencode", []string{"opencode", "serve", "--port", "5001"}, mine("OPENCODE_PASSWORD", "x", "XDG_DATA_HOME", "/tmp/sandbox/data"))
	fakeProc(t, proc, 105, 1, "opencode", []string{"opencode"}, mine("OPENCODE_PASSWORD", "x")) // a TUI
	fakeProc(t, proc, 106, 100, "opencode-pty", []string{"/home/me/.cache/opencode/bin/opencode-pty", "daemon"}, mine("OPENCODE_PASSWORD", "x"))
	fakeProc(t, proc, 107, 1, "opencode", []string{"opencode", "serve", "--port", "5002"}, nil)          // another user's
	fakeProc(t, proc, 108, 1, "opencode", []string{"opencode", "serve"}, mine("OPENCODE_PASSWORD", "x")) // no --port
	fakeProc(t, proc, 109, 1, "opencode", []string{"opencode", "serve", "--stdio"}, mine("OPENCODE_PASSWORD", "x"))
	if err := os.MkdirAll(filepath.Join(proc, "self"), 0o700); err != nil {
		t.Fatal(err)
	}

	found := Discover(proc, data)
	var got []string
	for _, f := range found {
		got = append(got, f.Name()+" "+f.URL+" "+strconv.Itoa(f.PID))
	}
	want := "t3code@127.0.0.1:42379 http://127.0.0.1:42379 100; systemd@127.0.0.1:4096 http://127.0.0.1:4096 101"
	if strings.Join(got, "; ") != want {
		t.Fatalf("found\n%s\nwant\n%s", strings.Join(got, "; "), want)
	}
	for pid, want := range map[int]string{100: "t3pw", 101: "unitpw"} {
		if pw, err := ProcessPassword(proc, pid); err != nil || pw != want {
			t.Errorf("pid %d: password %q, %v", pid, pw, err)
		}
	}
	if _, err := ProcessPassword(proc, 999); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("gone process: %v", err)
	}
	if _, err := ProcessPassword(proc, 103); err == nil || strings.Contains(err.Error(), "PATH") {
		t.Errorf("no password: %v", err)
	}
}

func TestServeURL(t *testing.T) {
	for _, c := range []struct {
		args string
		want string
	}{
		{"opencode serve --port 4096", "http://127.0.0.1:4096"},
		{"opencode serve --hostname ::1 --port 4096", "http://[::1]:4096"},
		{"opencode serve --hostname=[::] --port=4096", "http://127.0.0.1:4096"},
		{"opencode serve --hostname localhost --port 4096 --cors http://x", "http://localhost:4096"},
		{"opencode serve --port", ""},
		{"opencode serve --port 0", ""},
		{"opencode serve --port abc", ""},
		{"opencode run --port 4096", ""},
		{"node serve --port 4096", ""},
	} {
		got, ok := serveURL(strings.Fields(c.args))
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%q: %q, %v", c.args, got, ok)
		}
	}
}

func TestLauncherWithAnOddName(t *testing.T) {
	proc := t.TempDir()
	fakeProc(t, proc, 7, 1, "wrong", []string{"app"}, map[string]string{})
	fakeProc(t, proc, 50, 1, "my app", []string{"app"}, map[string]string{})
	fakeProc(t, proc, 100, 50, "a) S 7 (b", []string{"opencode", "serve", "--port", "1"}, map[string]string{})
	if got := launcher(proc, 100); got != "my app" {
		t.Fatalf("launcher %q", got)
	}
	if got := launcher(proc, 999); got != "opencode" {
		t.Fatalf("unknown launcher %q", got)
	}
}

func TestDataDir(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got := DataDir(env(map[string]string{"HOME": "/h"})); got != "/h/.local/share" {
		t.Error(got)
	}
	if got := DataDir(env(map[string]string{"HOME": "/h", "XDG_DATA_HOME": "/d/"})); got != "/d" {
		t.Error(got)
	}
}
