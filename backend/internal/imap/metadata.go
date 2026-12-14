package imap

import (
	"context"
	"fmt"

	"github.com/emersion/go-imap/v2/imapclient"
)

// GetMetadata reads one entry kept with the account itself (RFC 5464
// METADATA, mailbox ""); ok is false when the server has no such entry.
// Callers check MetadataAvailable first.
func (s *Session) GetMetadata(ctx context.Context, entry string) (value []byte, ok bool, err error) {
	var data *imapclient.GetMetadataData
	err = s.runCommand(ctx, func(c *imapclient.Client) error {
		d, err := c.GetMetadata("", []string{entry}, nil).Wait()
		data = d
		return err
	})
	if err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: get metadata failed", "accountID", s.AccountID, "entry", entry, "error", err)
		}
		return nil, false, fmt.Errorf("imap: get metadata %q: %w", entry, err)
	}
	v := data.Entries[entry]
	if v == nil {
		return nil, false, nil
	}
	return *v, true, nil
}

// SetMetadata writes one entry kept with the account itself (mailbox "");
// a nil value removes it.
func (s *Session) SetMetadata(ctx context.Context, entry string, value []byte) error {
	var v *[]byte
	if value != nil {
		v = &value
	}
	err := s.runCommand(ctx, func(c *imapclient.Client) error {
		return c.SetMetadata("", map[string]*[]byte{entry: v}).Wait()
	})
	if err != nil {
		if !isCtxErr(err) {
			s.logger().Error("imap: set metadata failed", "accountID", s.AccountID, "entry", entry, "error", err)
		}
		return fmt.Errorf("imap: set metadata %q: %w", entry, err)
	}
	return nil
}
