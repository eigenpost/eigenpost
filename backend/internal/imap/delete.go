package imap

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// PermanentDelete permanently removes one message that is already in the
// account's Trash folder. Implements Engine.PermanentDelete: permanent
// delete is only available for messages already in Trash -- every other
// folder's delete still just moves to Trash, via the existing Move method. Trash is
// resolved internally via ResolveSpecialFolder -- this method takes no
// folder argument, so it cannot be used to hard-delete from any other
// folder. Returns ErrUnsupported if Trash cannot be resolved (mirrors
// ResolveSpecialFolder's own contract), and ErrUnsupported{"UIDPLUS"} on a
// server without UIDPLUS: the message is then left flagged \Deleted but not
// expunged, since a plain EXPUNGE would also remove anything else flagged
// \Deleted in Trash (hardDeleteUIDPlusOnly).
func (s *Session) PermanentDelete(ctx context.Context, uid, uidValidity uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	trash, err := s.selectTrash(ctx, "permanent delete", uidValidity)
	if err != nil {
		return err
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	if err := s.hardDeleteUIDPlusOnly(ctx, trash, uidSet); err != nil {
		return fmt.Errorf("imap: permanent delete: uid %d in %q: %w", uid, trash, err)
	}

	s.logger().Debug("imap: permanently deleted message", "accountID", s.AccountID, "folder", trash, "uid", uid)
	return nil
}

// deleteAllBatch is how many messages one command of DeleteAll names: a
// large folder in one command outlasts the command timeout on Gmail and
// Outlook, and 500 scattered UIDs keep the command line under the 8 KB
// servers are asked to accept.
const deleteAllBatch = 500

// DeleteAll removes every message of folder whose UID is below uidNext.
// Implements Engine.DeleteAll:
//
//  1. one LIST resolves Trash and Junk;
//  2. a fresh SELECT checks uidValidity (ErrUIDValidityChanged, nothing
//     sent);
//  3. one UID SEARCH over 1:uidNext-1 finds the messages, so mail that arrived after the
//     person confirmed is never touched and the folder is never fetched;
//  4. in batches of deleteAllBatch: in Trash or Junk, or when the account
//     has no Trash, removed permanently (hardDeleteUIDPlusOnly); elsewhere
//     one UID MOVE (moveUIDs) to Trash. progress, when set, is told
//     (0, total) before the first batch and (done, total) after each.
//
// A failed batch ends the run; earlier batches stay done. The result names
// which of the two happened, even when Count is 0.
func (s *Session) DeleteAll(ctx context.Context, folder string, uidValidity, uidNext uint32, progress func(done, total uint32)) (DeleteAllResult, error) {
	if err := ctx.Err(); err != nil {
		return DeleteAllResult{}, err
	}
	if progress == nil {
		progress = func(uint32, uint32) {}
	}

	folders, err := s.listFolderNames(ctx)
	if err != nil {
		return DeleteAllResult{}, fmt.Errorf("imap: delete all: %w", err)
	}
	trash, trashErr := SpecialFolderIn(folders, SpecialFolderTrash)
	junk, junkErr := SpecialFolderIn(folders, SpecialFolderJunk)
	permanent := trashErr != nil || folder == trash || (junkErr == nil && folder == junk)
	out := DeleteAllResult{Result: DeleteAllMoved}
	if permanent {
		out.Result = DeleteAllDeleted
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !IsCtxErr(selectErr) {
			s.logger().Error("imap: delete all: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return DeleteAllResult{}, fmt.Errorf("imap: delete all: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return DeleteAllResult{}, fmt.Errorf("imap: delete all: %q: %w", folder, staleErr)
	}

	if uidNext <= 1 {
		progress(0, 0)
		return out, nil
	}
	var below imap.UIDSet
	below.AddRange(1, imap.UID(uidNext-1))

	uids, err := s.uidsIn(ctx, folder, below)
	if err != nil {
		return DeleteAllResult{}, fmt.Errorf("imap: delete all: %w", err)
	}
	total := uint32(len(uids))
	progress(0, total)

	var moved *MovedUIDs
	movedKnown := true
	for start := 0; start < len(uids); start += deleteAllBatch {
		batch := uids[start:min(start+deleteAllBatch, len(uids))]
		var uidSet imap.UIDSet
		for _, r := range uidRanges(batch) {
			uidSet.AddRange(imap.UID(r.First), imap.UID(r.Last))
		}
		if permanent {
			if err := s.hardDeleteUIDPlusOnly(ctx, folder, uidSet); err != nil {
				return DeleteAllResult{}, fmt.Errorf("imap: delete all: %q: %w", folder, err)
			}
		} else {
			data, err := s.moveUIDs(ctx, folder, uidSet, trash)
			if err != nil {
				if IsCtxErr(err) {
					s.logger().Info("imap: delete all: move canceled", "accountID", s.AccountID, "error", err)
				} else {
					s.logger().Error("imap: delete all: move failed", "accountID", s.AccountID, "folder", folder, "destFolder", trash, "error", err)
				}
				return DeleteAllResult{}, fmt.Errorf("imap: delete all: %q to %q: %w", folder, trash, missingMailboxFailure(trash, err))
			}
			moved, movedKnown = addMoved(moved, movedKnown, movedUIDsFromMoveData(trash, data))
		}
		progress(uint32(start+len(batch)), total)
	}

	out.Count = total
	if movedKnown && moved != nil && len(moved.UIDs) <= MaxUIDRanges {
		out.Moved = moved
	}
	s.logger().Debug("imap: deleted all", "accountID", s.AccountID, "folder", folder, "count", total, "result", out.Result)
	return out, nil
}

// addMoved adds one batch's destination UIDs to those of the batches
// before it, joining touching ranges. A batch without COPYUID, or under
// another UIDVALIDITY, makes the whole set unknown: a partial Undo would
// leave mail behind without saying so.
func addMoved(moved *MovedUIDs, known bool, batch *MovedUIDs) (*MovedUIDs, bool) {
	if !known || batch == nil || (moved != nil && moved.UIDValidity != batch.UIDValidity) {
		return nil, false
	}
	if moved == nil {
		return batch, true
	}
	ranges := append(moved.UIDs, batch.UIDs...)
	slices.SortFunc(ranges, func(a, b UIDRange) int { return cmp.Compare(a.First, b.First) })
	joined := ranges[:1]
	for _, r := range ranges[1:] {
		last := &joined[len(joined)-1]
		if r.First <= last.Last+1 {
			last.Last = max(last.Last, r.Last)
			continue
		}
		joined = append(joined, r)
	}
	moved.UIDs = joined
	return moved, true
}

// movedUIDsFromMoveData is where a move to folder put the messages, from
// the COPYUID data in data; nil when the server reported none.
func movedUIDsFromMoveData(folder string, data *imapclient.MoveData) *MovedUIDs {
	if data == nil || data.DestUIDs == nil || data.UIDValidity == 0 {
		return nil
	}
	uidSet, isUIDSet := data.DestUIDs.(imap.UIDSet)
	if !isUIDSet || len(uidSet) == 0 {
		return nil
	}
	moved := &MovedUIDs{Folder: folder, UIDValidity: data.UIDValidity}
	for _, r := range uidSet {
		if r.Start == 0 || r.Stop == 0 {
			return nil // "*" has no place in a COPYUID set
		}
		first, last := r.Start, r.Stop
		if first > last {
			first, last = last, first
		}
		moved.UIDs = append(moved.UIDs, UIDRange{First: uint32(first), Last: uint32(last)})
	}
	return moved
}

// MoveUIDs moves uids of folder to destFolder with one UID MOVE.
// Implements Engine.MoveUIDs.
func (s *Session) MoveUIDs(ctx context.Context, folder string, uidValidity uint32, uids []UIDRange, destFolder string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	selectErr, staleErr := s.selectForAction(ctx, folder, uidValidity)
	if selectErr != nil {
		if !IsCtxErr(selectErr) {
			s.logger().Error("imap: move uids: select failed", "accountID", s.AccountID, "folder", folder, "error", selectErr)
		}
		return fmt.Errorf("imap: move uids: select %q: %w", folder, selectErr)
	}
	if staleErr != nil {
		return fmt.Errorf("imap: move uids: %q: %w", folder, staleErr)
	}

	var uidSet imap.UIDSet
	for _, r := range uids {
		uidSet.AddRange(imap.UID(r.First), imap.UID(r.Last))
	}
	if _, err := s.moveUIDs(ctx, folder, uidSet, destFolder); err != nil {
		if IsCtxErr(err) {
			s.logger().Info("imap: move uids: canceled", "accountID", s.AccountID, "error", err)
			return err
		}
		s.logger().Error("imap: move uids: failed", "accountID", s.AccountID, "folder", folder, "destFolder", destFolder, "error", err)
		return fmt.Errorf("imap: move uids: %q to %q: %w", folder, destFolder, missingMailboxFailure(destFolder, err))
	}

	s.logger().Debug("imap: moved uids", "accountID", s.AccountID, "folder", folder, "destFolder", destFolder, "ranges", len(uids))
	return nil
}

// uidsIn is the messages of uidSet in the selected folder (folder is for
// log context), sorted, from one UID SEARCH.
func (s *Session) uidsIn(ctx context.Context, folder string, uidSet imap.UIDSet) ([]imap.UID, error) {
	var data *imap.SearchData
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		var err error
		data, err = c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{uidSet}}, nil).Wait()
		return err
	})
	if err != nil {
		if IsCtxErr(err) {
			s.logger().Info("imap: uids in: canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return nil, err
		}
		s.logger().Error("imap: uids in: SEARCH failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil, fmt.Errorf("search %q: %w", folder, &ErrUnavailable{Err: err})
	}
	uids := data.AllUIDs()
	slices.Sort(uids)
	return slices.Compact(uids), nil
}

// selectTrash resolves the account's Trash folder (ResolveSpecialFolder) and
// SELECTs it, PermanentDelete's first step. op names the
// calling operation for error-wrapping context. A non-zero uidValidity is
// checked against Trash's (selectForAction).
func (s *Session) selectTrash(ctx context.Context, op string, uidValidity uint32) (string, error) {
	trash, err := s.ResolveSpecialFolder(ctx, SpecialFolderTrash)
	if err != nil {
		return "", fmt.Errorf("imap: %s: %w", op, err)
	}

	selectErr, staleErr := s.selectForAction(ctx, trash, uidValidity)
	if selectErr != nil {
		if !IsCtxErr(selectErr) {
			s.logger().Error("imap: "+op+": select failed", "accountID", s.AccountID, "folder", trash, "error", selectErr)
		}
		return "", fmt.Errorf("imap: %s: select %q: %w", op, trash, selectErr)
	}
	if staleErr != nil {
		return "", fmt.Errorf("imap: %s: %q: %w", op, trash, staleErr)
	}

	return trash, nil
}

// hardDeleteUIDPlusOnly flags uidSet \Deleted in the currently selected
// folder and, only when the server advertises UIDPLUS, removes exactly those
// UIDs with UID EXPUNGE. It never
// falls back to a plain EXPUNGE, which would also remove every message
// another client flagged \Deleted in the same folder; this is the only
// hard-delete path (Drafts, Trash, and the move fallback). Without UIDPLUS
// the messages are left flagged
// \Deleted (most clients hide them; the next EXPUNGE by any client removes
// them) and ErrUnsupported{Capability: "UIDPLUS"} is returned.
func (s *Session) hardDeleteUIDPlusOnly(ctx context.Context, folder string, uidSet imap.UIDSet) error {
	// STORE and UID EXPUNGE must not be pipelined: RFC 3501 §5.5 lets a
	// server run commands sent without waiting concurrently, and Stalwart
	// then expunged before the \Deleted flag landed, leaving the message
	// (seen 2026-10-11).
	if err := s.storeFlags(ctx, uidSet, imap.StoreFlagsAdd, []string{string(imap.FlagDeleted)}); err != nil {
		return fmt.Errorf("store %s flag: %w", imap.FlagDeleted, err)
	}

	caps, capErr := s.Capabilities(ctx)
	if capErr != nil || !hasCapability(caps, "UIDPLUS") {
		s.logger().Warn("imap: hard delete: server lacks UIDPLUS; message left \\Deleted", "accountID", s.AccountID, "folder", folder)
		return &ErrUnsupported{Capability: "UIDPLUS"}
	}

	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		_, err := c.UIDExpunge(uidSet).Collect()
		return err
	})
	if err != nil {
		if IsCtxErr(err) {
			s.logger().Info("imap: hard delete: UID EXPUNGE canceled", "accountID", s.AccountID, "folder", folder, "error", err)
			return err
		}
		s.logger().Error("imap: hard delete: UID EXPUNGE failed", "accountID", s.AccountID, "folder", folder, "error", err)
		return fmt.Errorf("uid expunge: %w", &ErrUnavailable{Err: err})
	}
	return nil
}
