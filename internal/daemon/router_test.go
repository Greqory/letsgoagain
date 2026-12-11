package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Greqory/letsgoagain/internal/opencode"
	"github.com/Greqory/letsgoagain/internal/state"
)

// twoServers is a daemon following the shared service and a second server (as T3 Code runs), with the
// same session database behind both: a session written through one is readable through the other.
type twoServers struct {
	t      *testing.T
	d      *Daemon
	svc    *fakeAPI
	t3     *fakeAPI
	quota  *fakeQuota
	now    time.Time
	log    *bytes.Buffer
	status string
}

func newTwoServers(t *testing.T) *twoServers {
	h := &twoServers{t: t, svc: newFakeAPI(), t3: newFakeAPI(), quota: &fakeQuota{}, now: stopTime.Add(5 * time.Second), log: &bytes.Buffer{}}
	// One database: both fakes share the session maps.
	h.t3.sessions, h.t3.messages = h.svc.sessions, h.svc.messages
	cfg := Config{
		StatePath: filepath.Join(t.TempDir(), "state.json"),
		Sources: []Source{
			{Name: "service", Connect: func() (Server, error) { return h.svc, nil }},
			{Name: "t3", NoVersion: true, Connect: func() (Server, error) { return h.t3, nil }},
		},
		Quota: h.quota,
		Log:   log.New(h.log, "", 0),
		Now:   func() time.Time { return h.now },
	}
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.d = d
	d.handle(context.Background(), connected{"service", h.svc})
	d.handle(context.Background(), connected{"t3", h.t3})
	return h
}

func (h *twoServers) failedOn(src, id string) {
	h.svc.addFailed(id, "", stopTime)
	ev := opencode.Event{Type: opencode.EventExecutionFailed}
	ev.Data.SessionID, ev.Data.Error = id, json.RawMessage(limitErr)
	h.d.handle(context.Background(), eventMsg{src, ev})
}

func TestResumeGoesToTheServerThatRanTheSession(t *testing.T) {
	h := newTwoServers(t)
	h.failedOn("t3", "ses_a")
	st := h.d.st.Stops["ses_a"]
	if st == nil || st.Server != "t3" {
		t.Fatalf("stop %+v; log:\n%s", st, h.log)
	}
	h.now = st.NextAt
	h.d.handle(context.Background(), tick{})
	if h.t3.promptCount() != 1 || h.svc.promptCount() != 0 {
		t.Fatalf("prompts: t3 %d, service %d; log:\n%s", h.t3.promptCount(), h.svc.promptCount(), h.log)
	}
}

func TestOwnerSurvivesARestart(t *testing.T) {
	h := newTwoServers(t)
	h.failedOn("t3", "ses_a")
	d2, err := New(Config{StatePath: h.d.cfg.StatePath, Sources: h.d.cfg.Sources, Quota: h.quota, Log: log.New(h.log, "", 0), Now: h.d.cfg.Now})
	if err != nil {
		t.Fatal(err)
	}
	d2.handle(context.Background(), connected{"service", h.svc})
	d2.handle(context.Background(), connected{"t3", h.t3})
	h.now = d2.st.Stops["ses_a"].NextAt
	d2.handle(context.Background(), tick{})
	if h.t3.promptCount() != 1 || h.svc.promptCount() != 0 {
		t.Fatalf("prompts: t3 %d, service %d; log:\n%s", h.t3.promptCount(), h.svc.promptCount(), h.log)
	}
}

func TestRunningOnAnyServerBlocksTheResume(t *testing.T) {
	h := newTwoServers(t)
	h.failedOn("t3", "ses_a")
	h.svc.running["ses_a"] = true // another server is running it
	h.now = h.d.st.Stops["ses_a"].NextAt
	h.d.handle(context.Background(), tick{})
	if st := h.d.st.Stops["ses_a"]; st.Status != state.MovedOn || h.t3.promptCount()+h.svc.promptCount() != 0 {
		t.Fatalf("stop %+v; log:\n%s", st, h.log)
	}
}

func TestLosingOneServerKeepsTheOther(t *testing.T) {
	h := newTwoServers(t)
	h.failedOn("t3", "ses_a")
	h.d.handle(context.Background(), disconnected{"t3"})
	if h.d.api == nil {
		t.Fatal("still one server connected, but the daemon thinks it has none")
	}
	if ov := h.d.overview(context.Background()); !ov.Connected || len(ov.Servers) != 2 || ov.Servers[1].Connected || !ov.Servers[0].Connected {
		t.Fatalf("overview %+v", ov.Servers)
	}
	// The session's server is gone: the resume falls back to the one that is left.
	h.now = h.d.st.Stops["ses_a"].NextAt
	h.d.handle(context.Background(), tick{})
	if h.svc.promptCount() != 1 {
		t.Fatalf("service prompts %d; log:\n%s", h.svc.promptCount(), h.log)
	}
	h.d.handle(context.Background(), disconnected{"service"})
	if h.d.api != nil {
		t.Fatal("no server connected, but api is set")
	}
}

func TestActiveSessionsMergeAcrossServers(t *testing.T) {
	h := newTwoServers(t)
	h.svc.running["ses_a"] = true
	h.t3.running["ses_b"] = true
	ids, err := h.d.api.Active(context.Background())
	if err != nil || strings.Join(ids, ",") != "ses_a,ses_b" {
		t.Fatalf("active %v, %v", ids, err)
	}
	h.t3.activeErr = context.DeadlineExceeded
	if ids, err := h.d.api.Active(context.Background()); err != nil || len(ids) != 1 {
		t.Fatalf("one server failing: %v, %v", ids, err)
	}
}

// pump handles the connect loops' messages until the server name is connected.
func pump(t *testing.T, d *Daemon, ctx context.Context, name string) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case m := <-d.msgs:
			d.handle(ctx, m)
			if l, ok := m.(fromLoop); ok && l.src == name {
				if _, ok := l.msg.(connected); ok {
					return
				}
			}
		case <-timeout:
			t.Fatalf("%s never connected", name)
		}
	}
}

func TestFoundServersComeAndGo(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc, first, second := newFakeAPI(), newFakeAPI(), newFakeAPI()
	first.sessions, first.messages = svc.sessions, svc.messages
	second.sessions, second.messages = svc.sessions, svc.messages
	var listed []Source
	found := func(name string, pid int, api *fakeAPI) Source {
		return Source{Name: name, PID: pid, NoVersion: true, Connect: func() (Server, error) { return api, nil }}
	}
	now := stopTime.Add(5 * time.Second)
	logs := &bytes.Buffer{}
	d, err := New(Config{
		StatePath: filepath.Join(t.TempDir(), "state.json"),
		Sources:   []Source{{Name: "service", Connect: func() (Server, error) { return svc, nil }}},
		Discover:  func() []Source { return listed },
		Quota:     &fakeQuota{},
		Log:       log.New(logs, "", 0),
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	d.handle(ctx, connected{"service", svc})

	// T3 Code starts: its server is found and followed, but not the service once more.
	listed = []Source{found("service", 1, svc), found("t3code@127.0.0.1:42379", 10, first)}
	d.handle(ctx, tick{})
	pump(t, d, ctx, "t3code@127.0.0.1:42379")
	if ov := d.overview(ctx); len(ov.Servers) != 2 || !ov.Servers[1].Connected || ov.Servers[1].Name != "t3code@127.0.0.1:42379" {
		t.Fatalf("servers %+v; log:\n%s", ov.Servers, logs)
	}
	svc.addFailed("ses_a", "", stopTime)
	ev := opencode.Event{Type: opencode.EventExecutionFailed}
	ev.Data.SessionID, ev.Data.Error = "ses_a", json.RawMessage(limitErr)
	d.handle(ctx, eventMsg{"t3code@127.0.0.1:42379", ev})
	st := d.st.Stops["ses_a"]
	if st == nil || st.Server != "t3code@127.0.0.1:42379" {
		t.Fatalf("stop %+v; log:\n%s", st, logs)
	}

	// T3 Code restarts: the old server is gone, the new one listens on another port.
	oldGen := d.live["t3code@127.0.0.1:42379"].gen
	listed = []Source{found("t3code@127.0.0.1:51000", 11, second)}
	d.handle(ctx, tick{})
	if !strings.Contains(logs.String(), "OpenCode server t3code@127.0.0.1:42379 (pid 10) is gone") {
		t.Fatalf("log:\n%s", logs)
	}
	pump(t, d, ctx, "t3code@127.0.0.1:51000")
	d.handle(ctx, fromLoop{"t3code@127.0.0.1:42379", oldGen, connected{"t3code@127.0.0.1:42379", first}})
	if names := strings.Join(d.pool.names(), ","); names != "service,t3code@127.0.0.1:51000" {
		t.Fatalf("following %s", names)
	}

	// The session's server is gone; the resume goes to the new server of the same app, not the service.
	now = st.NextAt
	d.handle(ctx, tick{})
	if second.promptCount() != 1 || svc.promptCount()+first.promptCount() != 0 {
		t.Fatalf("prompts: new %d, service %d, old %d; log:\n%s", second.promptCount(), svc.promptCount(), first.promptCount(), logs)
	}
	if !strings.Contains(logs.String(), "resume sent via t3code@127.0.0.1:51000 (") {
		t.Fatalf("log:\n%s", logs)
	}

	// A new process on the same port is a new server.
	listed = []Source{found("t3code@127.0.0.1:51000", 12, second)}
	d.handle(ctx, tick{})
	if f := d.live["t3code@127.0.0.1:51000"]; f == nil || f.src.PID != 12 {
		t.Fatalf("live %+v", f)
	}
}
