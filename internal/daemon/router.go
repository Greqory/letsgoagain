package daemon

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/Greqory/letsgoagain/internal/opencode"
)

// Server is one OpenCode server the daemon follows: its API and its event stream.
type Server interface {
	API
	Events(ctx context.Context, types []string, connected func(), handle func(opencode.Event) error) error
}

// Source is a place to find a server: the shared service (service.json) or an extra one by URL, such as
// the one a GUI starts for its own sessions. Connect is called afresh before every (re)connect, so a
// changed port or password is picked up.
type Source struct {
	Name      string
	NoVersion bool // the server does not tell its version, so there is nothing to check against compat
	Connect   func() (Server, error)
}

// router is the API over every connected server. All servers share one session database (measured
// 2026-12-05: two servers listed the same sessions), but each runs only its own sessions and emits only
// their events. So reads of a session's data may go to any server, "is it running" must ask all of them,
// and anything that changes a session (prompt, notice) goes to the server that runs it.
type router struct {
	mu    sync.Mutex
	order []string
	apis  map[string]API
	owner map[string]string // session ID → the server it was last seen failing on
}

func newRouter(order []string) *router {
	return &router{order: order, apis: map[string]API{}, owner: map[string]string{}}
}

func (r *router) set(name string, api API) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if api == nil {
		delete(r.apis, name)
	} else {
		r.apis[name] = api
	}
}

func (r *router) setOwner(sessionID, name string) {
	if sessionID == "" || name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.owner[sessionID] = name
}

func (r *router) ownerOf(sessionID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.owner[sessionID]
}

// connected returns the connected servers' names in configuration order.
func (r *router) connected() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, n := range r.order {
		if r.apis[n] != nil {
			out = append(out, n)
		}
	}
	return out
}

func (r *router) get(name string) (API, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.apis[name]
	return a, ok
}

// candidates lists the connected servers to try for a session: its owner first, then the others.
func (r *router) candidates(sessionID string) []API {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []API
	owner := r.owner[sessionID]
	if a := r.apis[owner]; a != nil {
		out = append(out, a)
	}
	for _, n := range r.order {
		if a := r.apis[n]; a != nil && n != owner {
			out = append(out, a)
		}
	}
	return out
}

var errNoServer = errors.New("no OpenCode server connected")

// first runs f on the session's servers in turn until one answers other than "not found".
func first[T any](r *router, sessionID string, f func(API) (T, error)) (T, error) {
	var zero T
	cands := r.candidates(sessionID)
	if len(cands) == 0 {
		return zero, errNoServer
	}
	var err error
	for _, a := range cands {
		var v T
		if v, err = f(a); !errors.Is(err, opencode.ErrNotFound) {
			return v, err
		}
	}
	return zero, err
}

func (r *router) Session(ctx context.Context, id string) (opencode.Session, error) {
	return first(r, id, func(a API) (opencode.Session, error) { return a.Session(ctx, id) })
}

func (r *router) RecentMessages(ctx context.Context, id string, n int) ([]opencode.Message, error) {
	return first(r, id, func(a API) ([]opencode.Message, error) { return a.RecentMessages(ctx, id, n) })
}

// RootSessions merges the servers' lists (the same sessions appear on each), newest first.
func (r *router) RootSessions(ctx context.Context, limit int) ([]opencode.Session, error) {
	cands := r.candidates("")
	if len(cands) == 0 {
		return nil, errNoServer
	}
	seen := map[string]bool{}
	var out []opencode.Session
	var lastErr error
	ok := false
	for _, a := range cands {
		list, err := a.RootSessions(ctx, limit)
		if err != nil {
			lastErr = err
			continue
		}
		ok = true
		for _, s := range list {
			if !seen[s.ID] {
				seen[s.ID] = true
				out = append(out, s)
			}
		}
	}
	if !ok {
		return nil, lastErr
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Updated > out[j].Time.Updated })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Running asks every server: a session runs on one of them. A server that cannot answer makes the
// answer "unknown" unless another says it runs.
func (r *router) Running(ctx context.Context, id string) (bool, error) {
	cands := r.candidates(id)
	if len(cands) == 0 {
		return false, errNoServer
	}
	var firstErr error
	for _, a := range cands {
		running, err := a.Running(ctx, id)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if running {
			return true, nil
		}
	}
	return false, firstErr
}

// Active merges the running sessions of all servers; it fails only when none can answer.
func (r *router) Active(ctx context.Context) ([]string, error) {
	cands := r.candidates("")
	if len(cands) == 0 {
		return nil, errNoServer
	}
	seen := map[string]bool{}
	var out []string
	var lastErr error
	ok := false
	for _, a := range cands {
		ids, err := a.Active(ctx)
		if err != nil {
			lastErr = err
			continue
		}
		ok = true
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	if !ok {
		return nil, lastErr
	}
	sort.Strings(out)
	return out, nil
}

// via returns the server that changes a session's state: its owner, else the first connected one.
func (r *router) via(sessionID string) (API, error) {
	cands := r.candidates(sessionID)
	if len(cands) == 0 {
		return nil, errNoServer
	}
	return cands[0], nil
}

func (r *router) Prompt(ctx context.Context, id, text string) error {
	a, err := r.via(id)
	if err != nil {
		return err
	}
	return a.Prompt(ctx, id, text)
}

func (r *router) AddNotice(ctx context.Context, id, description, text string) (string, error) {
	a, err := r.via(id)
	if err != nil {
		return "", err
	}
	return a.AddNotice(ctx, id, description, text)
}

func (r *router) CancelNotice(ctx context.Context, id, inboxID string) error {
	a, err := r.via(id)
	if err != nil {
		return err
	}
	return a.CancelNotice(ctx, id, inboxID)
}

// Version is the first connected server's, for the one-line summaries.
func (r *router) Version() string {
	for _, n := range r.connected() {
		if a, ok := r.get(n); ok {
			if v := a.Version(); v != "" {
				return v
			}
		}
	}
	return ""
}
