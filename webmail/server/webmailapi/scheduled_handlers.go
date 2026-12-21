package webmailapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/smtp"
	"github.com/eigenpost/eigenpost/webmail/server/compose"
	"github.com/eigenpost/eigenpost/webmail/server/schedule"
)

// scheduledFolder is the folder scheduled messages wait in, found by name:
// no special-use flag names one.
const scheduledFolder = "Scheduled"

// How far ahead a message may be scheduled. Under a minute it may be
// claimed before the person sees the notice to undo it; past a year it is
// more likely a mistyped date than a plan.
const (
	minScheduleAhead = 60 * time.Second
	maxScheduleAhead = 365 * 24 * time.Hour
)

// ScheduleStore is the part of schedule.Store the handlers use.
type ScheduleStore interface {
	Insert(ctx context.Context, s schedule.Scheduled) (schedule.Scheduled, error)
	ListByAccount(ctx context.Context, accountID string) ([]schedule.Scheduled, error)
	DeleteByUID(ctx context.Context, accountID string, uid uint32) (schedule.Scheduled, error)
}

// ScheduleSender sends a scheduled message now; *schedule.Scheduler is the
// real one. SendNow returns once the send has started, with
// schedule.ErrNotFound or schedule.ErrBusy. On the bundled mox, Hold hands a
// message to mox to hold until its time (schedule.ErrNotHeld elsewhere) and
// TakeBack takes a held one back (schedule.ErrAlreadySending once mox can't).
type ScheduleSender interface {
	SendNow(ctx context.Context, accountID string, uid uint32) error
	Hold(ctx context.Context, userID, accountID string, cfg smtp.SMTPConfig, raw []byte, sendAt time.Time) (int64, error)
	TakeBack(ctx context.Context, row schedule.Scheduled) error
}

// NewScheduledHandlers serves scheduling a message, listing the account's
// schedules, sending one now and cancelling one. locks must be the instance
// the draft and send endpoints use, since scheduling removes a resumed
// draft as sending does.
func NewScheduledHandlers(store ScheduleStore, sender ScheduleSender, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/scheduled", handleScheduleMessage(store, sender, resolveConfig, resolveIMAP, locks))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/scheduled", handleListScheduled(store, resolveIMAP))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/scheduled/{uid}/send", handleSendScheduledNow(sender))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/scheduled/{uid}/cancel", handleCancelScheduled(store, sender, resolveIMAP))
	return mux
}

// scheduleRequestBody is Send's body plus when to send it.
type scheduleRequestBody struct {
	composeRequestBody
	SendAt *string `json:"sendAt"`
}

type scheduledMessageResponse struct {
	UID          uint32 `json:"uid"`
	UIDValidity  uint32 `json:"uidValidity"`
	SendAt       string `json:"sendAt"`
	DraftRemoved *bool  `json:"draftRemoved"`
}

type scheduledItem struct {
	UID         uint32  `json:"uid"`
	UIDValidity uint32  `json:"uidValidity"`
	SendAt      string  `json:"sendAt"`
	State       string  `json:"state"`
	Failure     *string `json:"failure"`
}

type scheduledListResponse struct {
	Folder *string         `json:"folder"`
	Items  []scheduledItem `json:"items"`
}

type cancelScheduledResponse struct {
	DraftUID uint32 `json:"draftUid"`
}

// handleScheduleMessage composes the message as Send would, stores it in
// Scheduled and records when to send it. The message's content lives only
// on the mail server. On the bundled mox it is handed to mox at once, which
// sends it at its time, Eigenpost running or not.
func handleScheduleMessage(store ScheduleStore, sender ScheduleSender, resolveConfig SmtpConfigResolver, resolveIMAP ImapResolver, locks *AccountLocks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		user, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteInternalError(w, r, errors.New("api: schedule: no authenticated user in request context"))
			return
		}

		var body scheduleRequestBody
		req := &body.composeRequestBody
		if !decodeComposeInto(w, r, &body, req) || !checkSendFields(w, req) {
			return
		}
		sendAt, ok := parseSendAt(w, body.SendAt, time.Now())
		if !ok {
			return
		}
		// It's sent with the account's outgoing server later; one that
		// has none would only fail then.
		cfg, ok := resolveSendConfig(w, r, resolveConfig, accountID)
		if !ok {
			return
		}

		withEngine(w, r, resolveIMAP, writeImapError, func(engine imap.Engine) {
			raw, ok := composeScheduled(w, r, engine, *req)
			if !ok {
				return
			}
			folder, err := engine.EnsureFolder(r.Context(), scheduledFolder)
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			// \Seen: it's the person's own message, not mail to read.
			uidValidity, uid, err := engine.AppendTo(r.Context(), folder, []string{`\Seen`}, raw)
			if err != nil {
				writeDraftError(w, r, err)
				return
			}

			row := schedule.Scheduled{
				UserID:      user.ID,
				AccountID:   accountID,
				Folder:      folder,
				UIDValidity: uidValidity,
				UID:         uid,
				SendAt:      sendAt,
			}
			// shortcut: a scheduled forward of several messages marks none of them forwarded;
			// store the list with the row if people miss the marks.
			if o := req.Origin; o != nil {
				row.Origin = &schedule.Origin{Folder: o.Folder, UID: o.UID, UIDValidity: o.UIDValidity, Kind: o.Action}
			}
			// Without its row, or refused by mox, the stored copy would never
			// be sent; it is taken out again so it isn't mistaken for a
			// scheduled one.
			removeCopy := func() {
				if delErr := engine.DeleteUID(r.Context(), folder, uid, uidValidity); delErr != nil {
					slog.Default().Warn("api: schedule: not scheduled, and the stored copy wasn't removed", "accountID", accountID, "uid", uid, "error", delErr)
				}
			}
			queueID, err := sender.Hold(r.Context(), user.ID, accountID, cfg, raw, sendAt)
			switch {
			case errors.Is(err, schedule.ErrNotHeld):
				// The webmail sends it at its time, as on any server.
			case errors.Is(err, schedule.ErrNotQueued):
				// mox holds it and sends it at its time, so it is kept as
				// scheduled; without its id it can't be taken back, and is
				// tidied up as sent once due.
				slog.Default().Error("api: schedule: mox holds the message, but its queue id wasn't found", "accountID", accountID, "uid", uid, "error", err)
				row.State = schedule.StateHeld
			case err != nil:
				removeCopy()
				writeSmtpError(w, r, err)
				return
			default:
				row.State, row.QueueID = schedule.StateHeld, queueID
			}
			stored, err := store.Insert(r.Context(), row)
			if err != nil {
				if row.State == schedule.StateHeld {
					if tbErr := sender.TakeBack(context.WithoutCancel(r.Context()), row); tbErr != nil {
						slog.Default().Error("api: schedule: not recorded, and mox still holds it", "accountID", accountID, "uid", uid, "error", tbErr)
					}
				}
				removeCopy()
				api.WriteInternalError(w, r, err)
				return
			}
			row = stored

			resp := scheduledMessageResponse{UID: row.UID, UIDValidity: row.UIDValidity, SendAt: formatSendAt(row.SendAt)}
			if req.DraftUID != nil {
				removed := removeDraft(r.Context(), engine, locks, accountID, *req.DraftUID)
				resp.DraftRemoved = &removed
			}
			api.WriteJSON(w, http.StatusCreated, resp)
		})
	}
}

// composeScheduled composes req as Send would deliver it, Bcc kept: the
// Bcc recipients are read back from it at send time and dropped from what
// goes out. On failure it has written the response.
func composeScheduled(w http.ResponseWriter, r *http.Request, engine imap.Engine, req composeRequestBody) ([]byte, bool) {
	msg := toOutgoingMessage(req)
	var extras composeExtras
	if !extras.attach(w, r, engine, req, &msg) {
		return nil, false
	}
	defer extras.release()
	if err := msg.Validate(); err != nil {
		writeSmtpError(w, r, err)
		return nil, false
	}
	_, raw, err := compose.Stored(msg, time.Now())
	if err != nil {
		writeComposeError(w, r, &extras, "message", err)
		return nil, false
	}
	return raw, true
}

// removeDraft deletes the draft a scheduled message was resumed from, as a
// send does. The message is safely stored by then, so a failure is only
// reported.
func removeDraft(ctx context.Context, engine imap.Engine, locks *AccountLocks, accountID string, draftUID uint32) bool {
	unlock := locks.Lock(accountID)
	err := engine.DeleteDraft(ctx, draftUID)
	unlock()
	if err != nil {
		slog.Default().Warn("api: schedule: message stored but draft not removed", "accountID", accountID, "draftUid", draftUID, "error", err)
		return false
	}
	return true
}

// parseSendAt reads sendAt, which must lie between a minute and a year
// after now. On failure it writes 400 invalid_request and returns false.
func parseSendAt(w http.ResponseWriter, raw *string, now time.Time) (time.Time, bool) {
	invalid := func(message string) (time.Time, bool) {
		api.WriteJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "invalid_request",
			"message": message,
			"field":   "sendAt",
		})
		return time.Time{}, false
	}
	if raw == nil || *raw == "" {
		return invalid("sendAt is required")
	}
	sendAt, err := time.Parse(time.RFC3339, *raw)
	if err != nil {
		return invalid("sendAt must be an RFC 3339 time")
	}
	switch {
	case sendAt.Before(now.Add(minScheduleAhead)):
		return invalid("sendAt must be at least a minute ahead")
	case sendAt.After(now.Add(maxScheduleAhead)):
		return invalid("sendAt must be at most a year ahead")
	}
	return sendAt.UTC(), true
}

func formatSendAt(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func handleListScheduled(store ScheduleStore, resolveIMAP ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		withEngine(w, r, resolveIMAP, writeImapError, func(engine imap.Engine) {
			resp := scheduledListResponse{Items: []scheduledItem{}}
			folder, err := engine.FindFolder(r.Context(), scheduledFolder)
			var notFound *imap.ErrNotFound
			switch {
			case errors.As(err, &notFound):
				// Never scheduled anything here yet.
			case err != nil:
				writeImapError(w, r, err)
				return
			default:
				resp.Folder = &folder
			}

			rows, err := store.ListByAccount(r.Context(), accountID)
			if err != nil {
				api.WriteInternalError(w, r, err)
				return
			}
			for _, row := range rows {
				item := scheduledItem{
					UID:         row.UID,
					UIDValidity: row.UIDValidity,
					SendAt:      formatSendAt(row.SendAt),
					State:       string(row.State),
				}
				if row.State == schedule.StateHeld {
					// Mox holds it; to the person it's waiting as any other.
					item.State = string(schedule.StateWaiting)
				}
				if row.Failure != "" {
					failure := string(row.Failure)
					item.Failure = &failure
				}
				resp.Items = append(resp.Items, item)
			}
			api.WriteJSON(w, http.StatusOK, resp)
		})
	}
}

func handleSendScheduledNow(sender ScheduleSender) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := parseDraftUID(w, r)
		if !ok {
			return
		}
		if err := sender.SendNow(r.Context(), r.PathValue("accountID"), uid); err != nil {
			writeScheduleError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}
}

// handleCancelScheduled ends a schedule and moves its message back to
// Drafts, so Edit is cancel, then open the draft. One mox holds is taken
// back from mox first.
func handleCancelScheduled(store ScheduleStore, sender ScheduleSender, resolveIMAP ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accountID := r.PathValue("accountID")
		uid, ok := parseDraftUID(w, r)
		if !ok {
			return
		}
		// The session comes first: with the server unreachable the schedule
		// stays as it was.
		withEngine(w, r, resolveIMAP, writeImapError, func(engine imap.Engine) {
			// The row goes first, so the scheduler never takes a message
			// taken back from mox for one mox sent.
			row, err := store.DeleteByUID(r.Context(), accountID, uid)
			if err != nil {
				writeScheduleError(w, r, err)
				return
			}
			if row.State == schedule.StateHeld {
				if err := sender.TakeBack(r.Context(), row); err != nil {
					if _, insErr := store.Insert(context.WithoutCancel(r.Context()), row); insErr != nil {
						slog.Default().Error("api: cancel schedule: mox still holds it, and the schedule couldn't be restored", "accountID", accountID, "uid", uid, "error", insErr)
					}
					writeScheduleError(w, r, err)
					return
				}
			}
			draftUID, err := engine.MoveToDrafts(r.Context(), row.Folder, row.UID, row.UIDValidity)
			if err != nil {
				restoreSchedule(r.Context(), store, row, err)
				writeDraftError(w, r, err)
				return
			}
			api.WriteJSON(w, http.StatusOK, cancelScheduledResponse{DraftUID: draftUID})
		})
	}
}

// restoreSchedule puts back a waiting schedule whose message couldn't be
// moved to Drafts, so it still goes out as planned; one mox held was taken
// back, so it comes back waiting, for the webmail to send. A failed one stays
// cancelled: put back, it would be sent at once, and a send that may
// already have happened would happen twice. A message that's gone needs
// no schedule.
func restoreSchedule(ctx context.Context, store ScheduleStore, row schedule.Scheduled, moveErr error) {
	log := slog.Default().With("accountID", row.AccountID, "uid", row.UID)
	var notFound *imap.ErrNotFound
	var changed *imap.ErrUIDValidityChanged
	if row.State == schedule.StateHeld {
		row.State, row.QueueID = schedule.StateWaiting, 0
	}
	if row.State != schedule.StateWaiting || errors.As(moveErr, &notFound) || errors.As(moveErr, &changed) {
		log.Warn("api: cancel schedule: message not moved to Drafts; schedule ended", "error", moveErr)
		return
	}
	if _, err := store.Insert(context.WithoutCancel(ctx), row); err != nil {
		log.Error("api: cancel schedule: message not moved to Drafts, and the schedule couldn't be restored", "error", err, "moveError", moveErr)
	}
}

// writeScheduleError maps the schedule errors in front of the shared ones.
func writeScheduleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, schedule.ErrNotFound):
		api.WriteJSON(w, http.StatusNotFound, map[string]any{
			"error":   "not_found",
			"message": api.MsgNotFound,
		})
	case errors.Is(err, schedule.ErrAlreadySending):
		api.WriteJSON(w, http.StatusConflict, map[string]any{
			"error":   "already_sending",
			"message": "It's already being sent",
		})
	case errors.Is(err, schedule.ErrBusy):
		api.WriteJSON(w, http.StatusConflict, map[string]any{
			"error":   "schedule_busy",
			"message": "It's being sent now",
		})
	default:
		api.WriteInternalError(w, r, err)
	}
}
