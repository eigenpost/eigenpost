package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/eigenpost/webmail/backend/internal/searchfilter"
)

// savedSearchesPrefix starts one field per mail account, its id after the
// colon: the searches the person saved there, in the order they chose.
const savedSearchesPrefix = "savedSearches:"

const (
	maxSavedSearches   = 20
	maxSavedSearchName = 60
	maxSavedSearchQ    = 200
)

// savedSearch is one entry, under the app's names. Pointers and omitempty
// keep the stored form canonical: false toggles and empty text drop out.
type savedSearch struct {
	Name    string             `json:"name"`
	Q       string             `json:"q,omitempty"`
	Scope   string             `json:"scope"`
	Folder  string             `json:"folder,omitempty"`
	Filters *savedSearchFilter `json:"filters,omitempty"`
	// Date is a preset that moves with the days, kept instead of its days.
	Date string `json:"date,omitempty"`
}

type savedSearchFilter struct {
	Unread      bool   `json:"unread,omitempty"`
	Flagged     bool   `json:"flagged,omitempty"`
	Attachments bool   `json:"attachments,omitempty"`
	From        string `json:"from,omitempty"`
	To          string `json:"to,omitempty"`
	With        string `json:"with,omitempty"`
	Since       string `json:"since,omitempty"`
	Until       string `json:"until,omitempty"`
	// A pointer, so a 0 sent is refused rather than read as absent.
	LargerMb *int `json:"largerMb,omitempty"`
}

// savedSearches accepts a list of up to maxSavedSearches searches, each
// checked as the search itself would check it.
func savedSearches(raw json.RawMessage) (json.RawMessage, error) {
	reason := errors.New("must be a list of up to 20 saved searches")
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, reason
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var list []savedSearch
	if err := dec.Decode(&list); err != nil || len(list) > maxSavedSearches {
		return nil, reason
	}
	for i := range list {
		if err := checkSavedSearch(&list[i]); err != nil {
			return nil, err
		}
	}
	if list == nil {
		list = []savedSearch{}
	}
	return json.Marshal(list)
}

// checkSavedSearch refuses an entry that couldn't run as a search, and
// clears an empty filters object.
func checkSavedSearch(s *savedSearch) error {
	if strings.TrimSpace(s.Name) == "" || utf8.RuneCountInString(s.Name) > maxSavedSearchName || hasControl(s.Name) {
		return errors.New("a saved search's name must be 1 to 60 characters")
	}
	if utf8.RuneCountInString(s.Q) > maxSavedSearchQ || hasControl(s.Q) {
		return errors.New("a saved search's words must be at most 200 characters")
	}
	switch s.Scope {
	case "folder":
		if n := utf8.RuneCountInString(s.Folder); n == 0 || n > 1000 {
			return errors.New("a saved search in one folder must name it")
		}
	case "all_folders":
		if s.Folder != "" {
			return errors.New("a saved search of all folders names no folder")
		}
	default:
		return errors.New("a saved search's scope must be folder or all_folders")
	}
	switch s.Date {
	case "", "today", "last7", "last30":
	default:
		return errors.New("a saved search's date must be today, last7 or last30")
	}

	empty := true
	if f := s.Filters; f != nil {
		if s.Date != "" && (f.Since != "" || f.Until != "") {
			return errors.New("a saved search has a date preset or days, not both")
		}
		in := searchfilter.Input{
			Unread: f.Unread, Flagged: f.Flagged, Attachments: f.Attachments,
			From: f.From, To: f.To, With: f.With, Since: f.Since, Until: f.Until,
		}
		if f.LargerMb != nil {
			in.Larger = strconv.Itoa(*f.LargerMb)
		}
		parsed, bad := searchfilter.Parse(in)
		if bad != nil {
			return errors.New("a saved search's filters: " + bad.Message)
		}
		empty = parsed.IsZero()
		if empty {
			s.Filters = nil
		}
	}
	if s.Q == "" && s.Date == "" && empty {
		return errors.New("a saved search must have words, a filter or a date")
	}
	return nil
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}
