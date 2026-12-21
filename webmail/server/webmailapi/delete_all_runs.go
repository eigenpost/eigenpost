package webmailapi

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/imap"
)

const (
	// deleteAllWait is how long POST delete-all waits for its run before
	// answering 202: a small folder is done by then and answered in one
	// request.
	deleteAllWait = 3 * time.Second
	// deleteAllKept is how long a finished run's outcome stays readable, for
	// the client's last poll.
	deleteAllKept = time.Minute
	// deleteAllLimit bounds one run; 10,000 messages take well under it.
	deleteAllLimit = time.Hour
)

type deleteAllKey struct{ userID, accountID, folder string }

// deleteAllRun is one Delete all or Empty, which outlives the request that
// started it: a large folder takes longer than proxies keep a request open.
type deleteAllRun struct {
	done, total uint32
	ended       time.Time // zero while running
	result      imap.DeleteAllResult
	err         error
	finished    chan struct{}
}

// deleteAllRuns holds the runs going, at most one per folder, and those
// that ended within deleteAllKept.
type deleteAllRuns struct {
	wait time.Duration
	mu   sync.Mutex
	runs map[deleteAllKey]*deleteAllRun
}

func newDeleteAllRuns() *deleteAllRuns {
	return &deleteAllRuns{wait: deleteAllWait, runs: make(map[deleteAllKey]*deleteAllRun)}
}

func deleteAllKeyFor(r *http.Request) deleteAllKey {
	user, _ := api.UserFromContext(r.Context())
	return deleteAllKey{user.ID, r.PathValue("accountID"), r.PathValue("folder")}
}

// pruneLocked forgets runs that ended more than deleteAllKept ago.
func (rs *deleteAllRuns) pruneLocked(now time.Time) {
	for key, run := range rs.runs {
		if !run.ended.IsZero() && now.Sub(run.ended) > deleteAllKept {
			delete(rs.runs, key)
		}
	}
}

// start records a new run for key; false while one is still running there.
func (rs *deleteAllRuns) start(key deleteAllKey) (*deleteAllRun, bool) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.pruneLocked(time.Now())
	if run, ok := rs.runs[key]; ok && run.ended.IsZero() {
		return nil, false
	}
	run := &deleteAllRun{finished: make(chan struct{})}
	rs.runs[key] = run
	return run, true
}

func (rs *deleteAllRuns) get(key deleteAllKey) *deleteAllRun {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.pruneLocked(time.Now())
	return rs.runs[key]
}

func (rs *deleteAllRuns) progress(run *deleteAllRun, done, total uint32) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	run.done, run.total = done, total
}

func (rs *deleteAllRuns) end(run *deleteAllRun, result imap.DeleteAllResult, err error) {
	rs.mu.Lock()
	run.ended, run.result, run.err = time.Now(), result, err
	rs.mu.Unlock()
	close(run.finished)
}

// run starts engine's DeleteAll in the background, detached from r so it
// carries on when the request ends; it releases engine when done.
func (rs *deleteAllRuns) run(r *http.Request, engine imap.Engine, run *deleteAllRun, uidValidity, uidNext uint32) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), deleteAllLimit)
	folder := r.PathValue("folder")
	go func() {
		defer cancel()
		res, err := engine.DeleteAll(ctx, folder, uidValidity, uidNext, func(done, total uint32) { rs.progress(run, done, total) })
		closeEngine(ctx, engine)
		rs.end(run, res, err)
	}()
}

// write answers with run's state: its progress (with runningStatus) while
// running, else what it ended with.
func (rs *deleteAllRuns) write(w http.ResponseWriter, r *http.Request, run *deleteAllRun, runningStatus int) {
	rs.mu.Lock()
	done, total, ended, res, err := run.done, run.total, !run.ended.IsZero(), run.result, run.err
	rs.mu.Unlock()
	switch {
	case !ended:
		api.WriteJSON(w, runningStatus, map[string]any{"running": true, "done": done, "total": total})
	case err != nil:
		writeImapError(w, r, err)
	default:
		api.WriteJSON(w, http.StatusOK, deleteAllResultJSON(res))
	}
}

func deleteAllResultJSON(res imap.DeleteAllResult) map[string]any {
	out := map[string]any{
		"running": false,
		"count":   res.Count,
		"result":  res.Result,
	}
	if res.Moved != nil {
		ranges := make([][2]uint32, len(res.Moved.UIDs))
		for i, r := range res.Moved.UIDs {
			ranges[i] = [2]uint32{r.First, r.Last}
		}
		out["moved"] = map[string]any{
			"folder":      res.Moved.Folder,
			"uidValidity": res.Moved.UIDValidity,
			"uids":        ranges,
		}
	}
	return out
}
