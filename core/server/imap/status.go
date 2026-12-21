package imap

import (
	"context"
	"errors"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// unselectCapability gates UNSELECT (RFC 3691); IMAP4rev2 includes it.
const unselectCapability = "UNSELECT"

// status asks for folder's counts with one STATUS. A folder the connection
// still has selected is left first: STATUS of the selected folder may answer
// what the connection saw at SELECT (RFC 3501 section 6.3.10 warns of it, and
// Outlook does it), so mail read elsewhere would stay counted as unread. The
// pool's ResetSelection only forgets the selection on our side.
func (s *Session) status(ctx context.Context, folder string, options *imap.StatusOptions) (*imap.StatusData, error) {
	if err := s.leaveFolder(ctx, folder); err != nil {
		return nil, err
	}
	var data *imap.StatusData
	err := s.runReadCommand(ctx, func(c *imapclient.Client) error {
		var err error
		data, err = c.Status(folder, options).Wait()
		return err
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// leaveFolder unselects folder if the connection has it selected. Where the
// server has no UNSELECT, or refuses it, the folder stays selected: CLOSE
// would expunge, and a count that may be old is better than none.
func (s *Session) leaveFolder(ctx context.Context, folder string) error {
	caps, err := s.Capabilities(ctx)
	if err != nil || !(hasCapability(caps, unselectCapability) || hasCapability(caps, imap4rev2Capability)) {
		return nil
	}
	s.mu.Lock()
	open := s.openFolder
	s.mu.Unlock()
	if !strings.EqualFold(open, folder) {
		return nil
	}
	err = s.runReadCommand(ctx, func(c *imapclient.Client) error {
		return c.Unselect().Wait()
	})
	var refused *imap.Error
	if errors.As(err, &refused) {
		s.logger().Debug("imap: UNSELECT refused; counting with the folder selected", "accountID", s.AccountID, "folder", folder, "error", err)
		return nil
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.openFolder = ""
	s.mu.Unlock()
	s.ResetSelection()
	return nil
}
