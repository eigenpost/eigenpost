package imap

import (
	"context"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// condstoreCapability is the IMAP capability token (RFC 7162) that gates the
// CHANGEDSINCE/MODSEQ machinery this file branches on.
const condstoreCapability = "CONDSTORE"

// listExtendedCapability is the IMAP capability token (RFC 5258) that gates
// passing a non-nil *imap.ListOptions to Client.List -- per that method's
// own doc comment, "a non-zero options value requires support for IMAP4rev2
// or the LIST-EXTENDED extension". Greenmail (this project's dev/test IMAP
// server) advertises neither, so ListFolders' ReturnSubscribed option
// (folders.go) must be capability-gated the same way selectOptionsFor gates
// CondStore below, rather than always requested.
const listExtendedCapability = "LIST-EXTENDED"

// imap4rev2Capability folds LIST-EXTENDED in, per RFC 9051 -- a server
// advertising IMAP4rev2 supports ListOptions without separately advertising
// LIST-EXTENDED.
const imap4rev2Capability = "IMAP4rev2"

// sortCapability is the IMAP capability token (RFC 5256) that gates issuing
// UID SORT -- ListMessages' cheap-enumerate-then-bounded-fetch path
// (messages.go) branches on this the same way selectOptionsFor branches
// on CONDSTORE below.
const sortCapability = "SORT"

// metadataCapability is the IMAP capability token (RFC 5464) that gates
// GetMetadata/SetMetadata (metadata.go).
const metadataCapability = "METADATA"

// MetadataAvailable reports whether the connected server keeps entries with
// the account (RFC 5464 METADATA). Unlike the checks below, a failed lookup
// is an error, not "unavailable": callers pick where data lives by it, and
// a passing failure must not send it elsewhere.
func (s *Session) MetadataAvailable(ctx context.Context) (bool, error) {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false, err
	}
	return hasCapability(caps, metadataCapability), nil
}

// sortAvailable reports whether the connected server advertised the SORT
// extension (RFC 5256) during capability discovery. Same "unavailable" ==
// "capability lookup failed" treatment as condstoreAvailable below.
func (s *Session) sortAvailable(ctx context.Context) bool {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false
	}
	return hasCapability(caps, sortCapability)
}

// listExtendedAvailable reports whether the connected server supports
// passing a non-nil *imap.ListOptions to Client.List (RFC 5258 LIST-
// EXTENDED, or IMAP4rev2 which folds it in). Same "unavailable" ==
// "capability lookup failed" treatment as condstoreAvailable.
func (s *Session) listExtendedAvailable(ctx context.Context) bool {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false
	}
	return hasCapability(caps, listExtendedCapability) || hasCapability(caps, imap4rev2Capability)
}

// listStatusAvailable reports whether LIST can return STATUS data inline
// (RFC 5819 LIST-STATUS, or IMAP4rev2 which includes it). It also needs
// LIST-EXTENDED, since the RETURN clause is an extended-LIST option.
func (s *Session) listStatusAvailable(ctx context.Context) bool {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false
	}
	return s.listExtendedAvailable(ctx) && (hasCapability(caps, "LIST-STATUS") || hasCapability(caps, imap4rev2Capability))
}

// partialFetchSafe reports whether partial BODY[...]<offset.size> fetches
// can be used. Greenmail answers them without the space RFC 3501 requires
// between "<offset>" and the literal ("BODY[TEXT]<0>{50}"), which go-imap
// rightly rejects -- failing the whole FETCH. Greenmail is recognized by
// its greeting; every other server gets the byte-limited fetch.
func (s *Session) partialFetchSafe() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !strings.Contains(strings.ToLower(s.greeting), "greenmail")
}

// hasCapability reports whether caps contains name, matched
// case-insensitively per RFC 3501 (capability tokens are case-insensitive).
func hasCapability(caps map[string]bool, name string) bool {
	for got := range caps {
		if strings.EqualFold(got, name) {
			return true
		}
	}
	return false
}

// condstoreAvailable reports whether the connected server advertised
// CONDSTORE (RFC 7162) during capability discovery (Session.Connect).
// Any error here (most commonly: not connected) is treated the same as
// "unavailable" by callers, which degrade gracefully rather than fail,
// so degradeOnUnsupported below never surfaces a
// capability lookup failure as a hard error on its own.
func (s *Session) condstoreAvailable(ctx context.Context) bool {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return false
	}
	return hasCapability(caps, condstoreCapability)
}

// selectOptionsFor returns the *imap.SelectOptions to use for a SELECT/
// EXAMINE against folder, branching on CONDSTORE capability presence and
// falling back to the baseline IMAP4rev1 equivalent rather than failing
// the request:
//
//   - CONDSTORE present: request SelectOptions.CondStore so the server
//     enables mod-sequence tracking for the mailbox and returns
//     SelectData.HighestModSeq, which is the prerequisite go-imap/v2 (see
//     `go doc github.com/emersion/go-imap/v2.SelectOptions` /
//     `.FetchOptions`) requires before CHANGEDSINCE/MODSEQ FETCH items can
//     be used on that connection at all.
//   - CONDSTORE absent: nil (baseline SELECT, unchanged from prior
//     behavior), since asking a non-CONDSTORE server for CondStore would
//     get the command rejected rather than gracefully ignored.
//
// Live updates read the HIGHESTMODSEQ it returns (idle.go).
func (s *Session) selectOptionsFor(ctx context.Context) *imap.SelectOptions {
	if !s.condstoreAvailable(ctx) {
		s.logger().Debug("imap: CONDSTORE not available; using baseline SELECT", "accountID", s.AccountID)
		return nil
	}
	s.logger().Debug("imap: CONDSTORE available; enabling CondStore on SELECT", "accountID", s.AccountID)
	return &imap.SelectOptions{CondStore: true}
}
