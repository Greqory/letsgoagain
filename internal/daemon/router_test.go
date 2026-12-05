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
