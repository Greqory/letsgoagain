package opencode

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Found is an `opencode serve` process on this machine, such as the private server a GUI (T3 Code)
// starts for its own sessions with a new port and password on every start.
type Found struct {
	PID      int
	URL      string
	Launcher string // the parent process's name, e.g. "t3code"
}

// Name says where the server comes from and where it listens, e.g. "t3code@127.0.0.1:42379".
func (f Found) Name() string {
	return f.Launcher + "@" + strings.TrimPrefix(f.URL, "http://")
}

// DataDir is where OpenCode keeps its session database for this environment: servers with the same one
// share the sessions.
func DataDir(getenv func(string) string) string {
	if d := getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Clean(d)
	}
	if h := getenv("HOME"); h != "" {
		return filepath.Join(h, ".local", "share")
	}
	return ""
}

// Discover lists the `opencode serve` processes under procDir (normally /proc) that use dataDir and
// were given their password by their environment; others are left out: a server without such a password
// made up a random one that only its launcher knows. The shared service (--service) has service.json.
// Processes of other users cannot be read and are skipped.
func Discover(procDir, dataDir string) []Found {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil
	}
	var out []Found
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(procDir, e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		url, ok := serveURL(strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00"))
		if !ok {
			continue
		}
		env, err := readEnviron(procDir, pid)
		if err != nil || serverPassword(env) == "" || DataDir(func(k string) string { return env[k] }) != dataDir {
			continue
		}
		out = append(out, Found{PID: pid, URL: url, Launcher: launcher(procDir, pid)})
	}
	return out
}

// ProcessPassword reads a found server's password from its environment, as it stands now. The password
// is never part of an error message.
func ProcessPassword(procDir string, pid int) (string, error) {
	env, err := readEnviron(procDir, pid)
	if err != nil {
		return "", err
	}
	pw := serverPassword(env)
	if pw == "" {
		return "", fmt.Errorf("process %d has no server password in its environment", pid)
	}
	return pw, nil
}

// serverPassword is what `opencode serve` uses (OpenCode 2.5: OPENCODE_PASSWORD, else
// OPENCODE_SERVER_PASSWORD, else a random one).
func serverPassword(env map[string]string) string {
	if pw := env["OPENCODE_PASSWORD"]; pw != "" {
		return pw
	}
	return env["OPENCODE_SERVER_PASSWORD"]
}

func readEnviron(procDir string, pid int) (map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(procDir, strconv.Itoa(pid), "environ"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("process %d is gone", pid)
		}
		return nil, fmt.Errorf("environment of process %d: %w", pid, err)
	}
	env := map[string]string{}
	for _, kv := range strings.Split(string(raw), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env, nil
}

// serveURL reads the address from an `opencode serve --port N [--hostname H]` command line. A server
// without --port is left out: where it listens is not on its command line.
func serveURL(argv []string) (string, bool) {
	if len(argv) < 2 || filepath.Base(argv[0]) != "opencode" || argv[1] != "serve" {
		return "", false
	}
	host, port := "", ""
	for i := 2; i < len(argv); i++ {
		name, val, hasVal := strings.Cut(argv[i], "=")
		switch name {
		case "--service", "--stdio":
			return "", false
		case "--port", "--hostname":
			if !hasVal {
				if i+1 >= len(argv) {
					return "", false
				}
				i++
				val = argv[i]
			}
			if name == "--port" {
				port = val
			} else {
				host = val
			}
		}
	}
	if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
		return "", false
	}
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(strings.Trim(host, "[]"), port), true
}

// launcher is the name of the process that started pid, from /proc/<pid>/stat.
func launcher(procDir string, pid int) string {
	raw, err := os.ReadFile(filepath.Join(procDir, strconv.Itoa(pid), "stat"))
	if err != nil {
		return "opencode"
	}
	// "pid (comm) state ppid …"; comm may hold spaces and parentheses.
	i := strings.LastIndexByte(string(raw), ')')
	if i < 0 {
		return "opencode"
	}
	fields := strings.Fields(string(raw[i+1:]))
	if len(fields) < 2 {
		return "opencode"
	}
	comm, err := os.ReadFile(filepath.Join(procDir, fields[1], "comm"))
	if err != nil || strings.TrimSpace(string(comm)) == "" {
		return "opencode"
	}
	return strings.TrimSpace(string(comm))
}
