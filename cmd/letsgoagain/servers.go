package main

import (
	"errors"
	"flag"
	"fmt"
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
}

type urlList []string

func (l *urlList) String() string     { return strings.Join(*l, ",") }
func (l *urlList) Set(v string) error { *l = append(*l, v); return nil }

func (o *serverOpts) register(fs *flag.FlagSet) {
	fs.Var(&o.urls, "server", "URL of an extra OpenCode server to follow (repeatable), e.g. http://127.0.0.1:4096")
	fs.StringVar(&o.passwordFile, "server-password-file", "", "file (mode 600) with the password of the --server servers")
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
	return out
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
