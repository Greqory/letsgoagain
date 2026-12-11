package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/Greqory/letsgoagain/internal/daemon"
	"github.com/Greqory/letsgoagain/internal/opencode"
)

// serverOpts names extra OpenCode servers to follow besides the shared service, such as the one a GUI
// starts for its own sessions (all servers share the session database, but each runs and reports only
// its own sessions).
type serverOpts struct {
	urls         urlList
	passwordFile string
	noDiscover   bool
}

type urlList []string

func (l *urlList) String() string     { return strings.Join(*l, ",") }
func (l *urlList) Set(v string) error { *l = append(*l, v); return nil }

func (o *serverOpts) register(fs *flag.FlagSet) {
	fs.Var(&o.urls, "server", "URL of an extra OpenCode server to follow (repeatable), e.g. http://127.0.0.1:4096")
	fs.StringVar(&o.passwordFile, "server-password-file", "", "file (mode 600) with the password of the --server servers")
	fs.BoolVar(&o.noDiscover, "no-discover", false, "do not look for other \"opencode serve\" processes (such as T3 Code's)")
}

func (o serverOpts) validate() error {
	for _, raw := range o.urls {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("--server %q: want a URL like http://127.0.0.1:4096", raw)
		}
	}
	if len(o.urls) > 0 && o.passwordFile == "" {
		return errors.New("--server needs --server-password-file")
	}
	if o.passwordFile != "" && !filepath.IsAbs(o.passwordFile) {
		return fmt.Errorf("--server-password-file %q must be an absolute path (the systemd unit does not expand ~)", o.passwordFile)
	}
	return nil
}

// flags are the daemon flags that recreate these options, for the systemd unit.
func (o serverOpts) flags() []string {
	var out []string
	for _, u := range o.urls {
		out = append(out, "--server", systemdQuote(u))
	}
	if o.passwordFile != "" {
		out = append(out, "--server-password-file", systemdQuote(o.passwordFile))
	}
	if o.noDiscover {
		out = append(out, "--no-discover")
	}
	return out
}

// discover finds the other `opencode serve` processes that share this user's sessions, such as the one
// T3 Code starts with a new port and password on every start; nil with --no-discover. A server already
// followed as the service or a --server (same local port) is left out.
func (o serverOpts) discover(procDir, servicePath, dataDir string) func() []daemon.Source {
	if o.noDiscover {
		return nil
	}
	return func() []daemon.Source {
		known := map[string]bool{}
		if s, err := opencode.ReadService(servicePath); err == nil {
			known[localPort(s.URL)] = true
		}
		for _, u := range o.urls {
			known[localPort(u)] = true
		}
		var out []daemon.Source
		for _, f := range opencode.Discover(procDir, dataDir) {
			if p := localPort(f.URL); p != "" && known[p] {
				continue
			}
			f := f
			out = append(out, daemon.Source{Name: f.Name(), NoVersion: true, PID: f.PID, Connect: func() (daemon.Server, error) {
				pw, err := opencode.ProcessPassword(procDir, f.PID)
				if err != nil {
					return nil, err
				}
				return opencode.NewClient(opencode.Service{URL: f.URL, Password: pw}), nil
			}})
		}
		return out
	}
}

// localPort is the port of a URL on this machine, else "".
func localPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch h := u.Hostname(); {
	case h == "localhost", h == "0.0.0.0", h == "::":
	default:
		if ip := net.ParseIP(h); ip == nil || !ip.IsLoopback() {
			return ""
		}
	}
	return u.Port()
}

// sources lists the shared service first, then the extra servers. Each source reads its service.json or
// password file afresh on every connect.
func (o serverOpts) sources(servicePath string) []daemon.Source {
	srcs := []daemon.Source{{Name: "service", Connect: func() (daemon.Server, error) {
		s, err := opencode.ReadService(servicePath)
		if err != nil {
			return nil, err
		}
		return opencode.NewClient(s), nil
	}}}
	for _, raw := range o.urls {
		raw := raw
		name := raw
		if u, err := url.Parse(raw); err == nil {
			name = u.Host
		}
		srcs = append(srcs, daemon.Source{Name: name, NoVersion: true, Connect: func() (daemon.Server, error) {
			pw, err := opencode.ReadPasswordFile(o.passwordFile)
			if err != nil {
				return nil, err
			}
			return opencode.NewClient(opencode.Service{URL: raw, Password: pw}), nil
		}})
	}
	return srcs
}
