package dnspub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/digitalocean/godo"
)

// fakeDigitalOcean is DigitalOcean's DNS API, as much as our provider uses:
// listing a domain's records three to a page, adding one, deleting one by
// ID. It takes its one token.
type fakeDigitalOcean struct {
	t      *testing.T
	URL    string
	Token  string
	mu     sync.Mutex
	nextID int
	recs   map[string][]godo.DomainRecord // domain → records
}

func newFakeDigitalOcean(t *testing.T, zones ...string) *fakeDigitalOcean {
	t.Helper()
	f := &fakeDigitalOcean{t: t, Token: "do-token", recs: map[string][]godo.DomainRecord{}}
	for _, z := range zones {
		f.recs[z] = nil
	}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.URL = srv.URL + "/"
	return f
}

// at is the zone's records of typ at name, as "priority weight port flags
// tag data".
func (f *fakeDigitalOcean) at(name, typ string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for zone, list := range f.recs {
		for _, r := range list {
			full := zone
			if r.Name != "@" {
				full = r.Name + "." + zone
			}
			if full == name && r.Type == typ {
				out = append(out, fmt.Sprintf("%d %d %d %d %s %s", r.Priority, r.Weight, r.Port, r.Flags, r.Tag, r.Data))
			}
		}
	}
	return out
}

func (f *fakeDigitalOcean) reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		f.t.Errorf("fake DigitalOcean answer: %v", err)
	}
}

func (f *fakeDigitalOcean) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.Token {
		f.reply(w, http.StatusUnauthorized, map[string]string{"id": "unauthorized", "message": "Unable to authenticate you"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	rest, _ := strings.CutPrefix(r.URL.Path, "/v2/domains/")
	parts := strings.Split(rest, "/")
	list, ok := f.recs[parts[0]]
	if !ok || len(parts) < 2 || parts[1] != "records" {
		f.reply(w, http.StatusNotFound, map[string]string{"id": "not_found", "message": "The resource you were accessing could not be found."})
		return
	}
	switch {
	case r.Method == http.MethodGet:
		const size = 3
		page, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil || page < 1 {
			page = 1
		}
		start, end := min((page-1)*size, len(list)), min(page*size, len(list))
		pages := map[string]string{}
		link := func(n int) string { return fmt.Sprintf("%sv2/domains/%s/records?page=%d", f.URL, parts[0], n) }
		if page > 1 {
			pages["prev"] = link(page - 1)
		}
		if end < len(list) {
			pages["next"] = link(page + 1)
		}
		f.reply(w, http.StatusOK, map[string]any{"domain_records": list[start:end], "links": map[string]any{"pages": pages}, "meta": map[string]int{"total": len(list)}})
	case r.Method == http.MethodPost:
		var in godo.DomainRecordEditRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			f.reply(w, http.StatusUnprocessableEntity, map[string]string{"id": "unprocessable_entity", "message": err.Error()})
			return
		}
		f.nextID++
		rec := godo.DomainRecord{ID: f.nextID, Type: in.Type, Name: in.Name, Data: in.Data, Priority: in.Priority, Port: in.Port, TTL: in.TTL, Weight: in.Weight, Flags: in.Flags, Tag: in.Tag}
		f.recs[parts[0]] = append(list, rec)
		f.reply(w, http.StatusCreated, map[string]any{"domain_record": rec})
	case r.Method == http.MethodDelete && len(parts) == 3:
		id, err := strconv.Atoi(parts[2])
		if err != nil || !slices.ContainsFunc(list, func(x godo.DomainRecord) bool { return x.ID == id }) {
			f.reply(w, http.StatusNotFound, map[string]string{"id": "not_found", "message": "not found"})
			return
		}
		f.recs[parts[0]] = slices.DeleteFunc(list, func(x godo.DomainRecord) bool { return x.ID == id })
		w.WriteHeader(http.StatusNoContent)
	default:
		f.reply(w, http.StatusMethodNotAllowed, map[string]string{"id": "method_not_allowed", "message": r.Method})
	}
}

// useDigitalOcean points our DigitalOcean provider at f until the test
// ends. Not for parallel tests: the address is the package's.
func useDigitalOcean(t *testing.T, f *fakeDigitalOcean) {
	old := digitalOceanAPI
	digitalOceanAPI = f.URL
	t.Cleanup(func() { digitalOceanAPI = old })
}
