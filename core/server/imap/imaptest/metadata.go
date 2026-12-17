package imaptest

import (
	"bufio"
	"io"
	"strconv"
	"strings"
)

// Metadata returns the server's entry on mailbox "", ok false when unset.
func (s *Server) Metadata(entry string) (value []byte, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.metadata[entry]
	return v, ok
}

// handleGetMetadata answers GETMETADATA "" ("<entry>") for one entry on
// mailbox "", the only form Session.GetMetadata sends.
func (s *Server) handleGetMetadata(w *bufio.Writer, tag, rest string) {
	open, end := strings.Index(rest, "("), strings.LastIndex(rest, ")")
	if open < 0 || end < open {
		writeLine(w, tag+" BAD GETMETADATA wants an entry list")
		w.Flush()
		return
	}
	entry := unquoteIMAPString(rest[open+1 : end])
	s.mu.Lock()
	v, ok := s.metadata[entry]
	s.mu.Unlock()
	value := "NIL"
	if ok {
		value = "{" + strconv.Itoa(len(v)) + "}\r\n" + string(v)
	}
	writeLine(w, `* METADATA "" (`+strconv.Quote(entry)+" "+value+")")
	writeLine(w, tag+" OK GETMETADATA completed")
	w.Flush()
}

// handleSetMetadata takes SETMETADATA "" ("<entry>" <value>) for one entry,
// the value NIL, quoted, or a literal. It returns false when the
// connection broke while reading the literal.
func (s *Server) handleSetMetadata(r *bufio.Reader, w *bufio.Writer, tag, rest string) bool {
	open := strings.Index(rest, "(")
	if open < 0 {
		writeLine(w, tag+" BAD SETMETADATA wants an entry list")
		w.Flush()
		return true
	}
	list := rest[open+1:]
	entryTok := firstToken(list)
	entry := unquoteIMAPString(entryTok)
	valueTok := strings.TrimSuffix(strings.TrimSpace(list[strings.Index(list, entryTok)+len(entryTok):]), ")")

	var value []byte
	switch {
	case strings.EqualFold(valueTok, "NIL"):
		value = nil
	case strings.HasPrefix(valueTok, "{"):
		sizeTok := strings.Trim(valueTok, "{}")
		nonSync := strings.HasSuffix(sizeTok, "+")
		size, err := strconv.Atoi(strings.TrimSuffix(sizeTok, "+"))
		if err != nil {
			writeLine(w, tag+" BAD SETMETADATA bad literal size")
			w.Flush()
			return true
		}
		if !nonSync {
			writeLine(w, "+ Ready for literal data")
			w.Flush()
		}
		value = make([]byte, size)
		if _, err := io.ReadFull(r, value); err != nil {
			return false
		}
		// The rest of the command line, ")" and CRLF, follows the literal.
		if _, err := r.ReadString('\n'); err != nil {
			return false
		}
	default:
		value = []byte(unquoteIMAPString(valueTok))
	}

	s.mu.Lock()
	if s.metadata == nil {
		s.metadata = map[string][]byte{}
	}
	if value == nil {
		delete(s.metadata, entry)
	} else {
		s.metadata[entry] = value
	}
	s.mu.Unlock()
	writeLine(w, tag+" OK SETMETADATA completed")
	w.Flush()
	return true
}
