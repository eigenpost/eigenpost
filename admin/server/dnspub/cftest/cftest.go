// Package cftest is a fake of the parts of Cloudflare's API Eigenpost uses:
// token checks, zones, and a zone's DNS records. Its client reaches it at
// Cloudflare's own address, so the code under test needs no other.
package cftest

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Record is one DNS record as the fake keeps it: its absolute name without
// the final dot and its content as Cloudflare answers it (TXT quoted, MX and
// CNAME targets without the dot, SRV "weight port target").
type Record struct {
	ID       string
	Type     string
	Name     string
	Content  string
	Priority uint16
	// SRV
	Weight, Port uint16
	Target       string
	// CAA
	Flags      int
	Tag, Value string
	// TLSA
	Usage, Selector, MatchingType uint8
	Certificate                   string
}

// Server is the fake. Set its fields before the code under test calls it.
type Server struct {
	// Token is the one token it takes; empty takes any.
	Token string
	// ReadsSettings makes zone settings readable, as for a token that can do
	// more than DNS.
	ReadsSettings bool
	// Changed, when set, hears of each record added or deleted through the
	// API, as a test DNS server would serve them.
	Changed func(r Record, added bool)

	mu      sync.Mutex
	zones   map[string]string // name → id
	records map[string][]Record
	down    bool
	refuse  map[string]bool // record names whose changes fail
	target  *url.URL
}

// New starts a fake with the zones named, closed when the test ends.
func New(t *testing.T, zones ...string) *Server {
	t.Helper()
	s := &Server{zones: map[string]string{}, records: map[string][]Record{}, refuse: map[string]bool{}}
	for _, z := range zones {
		s.zones[z] = rand.Text()
	}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.target = target
	return s
}

// Client reaches the fake wherever a request is addressed.
func (s *Server) Client() *http.Client {
	return &http.Client{Transport: rewrite{target: s.target}}
}

type rewrite struct{ target *url.URL }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = r.target.Scheme, r.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

// SetDown makes every call fail with 503.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// RefuseChanges makes adding or deleting records at name fail.
func (s *Server) RefuseChanges(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse[name] = true
}

// Add puts a record in zone, as someone else made it.
func (s *Server) Add(zone string, r Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.ID = rand.Text()
	s.records[zone] = append(s.records[zone], r)
}

// Records is zone's records, in the order made.
func (s *Server) Records(zone string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.records[zone])
}

// At is the records at name of type typ ("" for any), across zones.
func (s *Server) At(name, typ string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	for _, list := range s.records {
		for _, r := range list {
			if r.Name == name && (typ == "" || r.Type == typ) {
				out = append(out, r)
			}
		}
	}
	return out
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if s.Token != "" && r.Header.Get("Authorization") != "Bearer "+s.Token {
		fail(w, http.StatusUnauthorized, "Invalid API Token")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/client/v4")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/user/tokens/verify":
		ok(w, map[string]string{"id": "token", "status": "active"}, 1)
	case path == "/zones" && r.Method == http.MethodGet:
		var out []map[string]string
		for name, id := range s.zones {
			if n := r.URL.Query().Get("name"); n == "" || n == name {
				out = append(out, map[string]string{"id": id, "name": name})
			}
		}
		slices.SortFunc(out, func(a, b map[string]string) int { return strings.Compare(a["name"], b["name"]) })
		// Paged as Cloudflare pages: 20 a page unless asked, the total of all.
		total, perPage, page := len(out), 20, 1
		if n, err := strconv.Atoi(r.URL.Query().Get("per_page")); err == nil && n > 0 {
			perPage = n
		}
		if n, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && n > 0 {
			page = n
		}
		out = out[min(len(out), (page-1)*perPage):min(len(out), page*perPage)]
		okPage(w, out, total)
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "settings":
		if !s.ReadsSettings {
			fail(w, http.StatusForbidden, "Unauthorized to access requested resource")
			return
		}
		ok(w, []any{}, 0)
	case len(parts) >= 3 && parts[0] == "zones" && parts[2] == "dns_records":
		zone := s.zoneOf(parts[1])
		if zone == "" {
			fail(w, http.StatusNotFound, "no such zone")
			return
		}
		switch {
		case len(parts) == 3 && r.Method == http.MethodGet:
			s.list(w, r, zone)
		case len(parts) == 3 && r.Method == http.MethodPost:
			s.create(w, r, zone)
		case len(parts) == 4 && r.Method == http.MethodDelete:
			s.delete(w, zone, parts[3])
		default:
			fail(w, http.StatusMethodNotAllowed, "not here")
		}
	default:
		fail(w, http.StatusNotFound, "no such route")
	}
}

func (s *Server) zoneOf(id string) string {
	for name, zid := range s.zones {
		if zid == id {
			return name
		}
	}
	return ""
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, zone string) {
	q := r.URL.Query()
	out := []map[string]any{}
	for _, rec := range s.records[zone] {
		switch {
		case q.Get("type") != "" && q.Get("type") != rec.Type,
			q.Get("name") != "" && q.Get("name") != rec.Name,
			q.Has("content.exact") && q.Get("content.exact") != rec.Content,
			q.Has("content.contains") && !strings.Contains(rec.Content, q.Get("content.contains")):
			continue
		}
		out = append(out, answer(rec))
	}
	ok(w, out, len(out))
}

func answer(r Record) map[string]any {
	out := map[string]any{"id": r.ID, "type": r.Type, "name": r.Name, "content": r.Content, "ttl": 1}
	switch r.Type {
	case "MX":
		out["priority"] = r.Priority
	case "SRV":
		out["data"] = map[string]any{"priority": r.Priority, "weight": r.Weight, "port": r.Port, "target": r.Target}
	case "CAA":
		out["data"] = map[string]any{"flags": r.Flags, "tag": r.Tag, "value": r.Value}
	case "TLSA":
		out["data"] = map[string]any{"usage": r.Usage, "selector": r.Selector, "matching_type": r.MatchingType, "certificate": r.Certificate}
	}
	return out
}

func (s *Server) create(w http.ResponseWriter, r *http.Request, zone string) {
	var in struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Content  string `json:"content"`
		Priority uint16 `json:"priority"`
		Data     struct {
			Priority uint16 `json:"priority"`
			Weight   uint16 `json:"weight"`
			Port     uint16 `json:"port"`
			Target   string `json:"target"`
			Flags    *int   `json:"flags"`
			Tag      string `json:"tag"`
			Value    string `json:"value"`
			// TLSA
			Usage        *uint8 `json:"usage"`
			Selector     *uint8 `json:"selector"`
			MatchingType *uint8 `json:"matching_type"`
			Certificate  string `json:"certificate"`
		} `json:"data"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	// Cloudflare takes names relative to the zone, or absolute.
	name := strings.TrimSuffix(in.Name, ".")
	switch {
	case name == "@" || name == "":
		name = zone
	case name != zone && !strings.HasSuffix(name, "."+zone):
		name += "." + zone
	}
	if s.refuse[name] {
		fail(w, http.StatusBadRequest, "refused")
		return
	}
	rec := Record{ID: rand.Text(), Type: in.Type, Name: name, Content: in.Content, Priority: in.Priority}
	switch in.Type {
	case "SRV":
		target := in.Data.Target
		if target != "." {
			target = strings.TrimSuffix(target, ".")
		}
		rec.Priority, rec.Weight, rec.Port, rec.Target = in.Data.Priority, in.Data.Weight, in.Data.Port, target
		rec.Content = fmt.Sprintf("%d %d %s", in.Data.Weight, in.Data.Port, target)
	case "CAA":
		if in.Data.Flags != nil {
			rec.Flags = *in.Data.Flags
		}
		rec.Tag, rec.Value = in.Data.Tag, in.Data.Value
		rec.Content = fmt.Sprintf("%d %s %q", rec.Flags, rec.Tag, rec.Value)
	case "TLSA":
		// As Cloudflare: the data fields are required, the content only answered.
		d := in.Data
		if d.Usage == nil || d.Selector == nil || d.MatchingType == nil || d.Certificate == "" {
			fail(w, http.StatusBadRequest, "TLSA needs data")
			return
		}
		rec.Usage, rec.Selector, rec.MatchingType, rec.Certificate = *d.Usage, *d.Selector, *d.MatchingType, d.Certificate
		rec.Content = fmt.Sprintf("%d %d %d %s", rec.Usage, rec.Selector, rec.MatchingType, rec.Certificate)
	}
	s.records[zone] = append(s.records[zone], rec)
	if s.Changed != nil {
		s.Changed(rec, true)
	}
	ok(w, answer(rec), 1)
}

func (s *Server) delete(w http.ResponseWriter, zone, id string) {
	list := s.records[zone]
	i := slices.IndexFunc(list, func(r Record) bool { return r.ID == id })
	if i < 0 {
		fail(w, http.StatusNotFound, "no such record")
		return
	}
	if s.refuse[list[i].Name] {
		fail(w, http.StatusBadRequest, "refused")
		return
	}
	rec := list[i]
	s.records[zone] = slices.Delete(list, i, i+1)
	if s.Changed != nil {
		s.Changed(rec, false)
	}
	ok(w, answer(rec), 1)
}

func ok(w http.ResponseWriter, result any, count int) {
	write(w, http.StatusOK, map[string]any{
		"success": true, "errors": []any{}, "result": result,
		"result_info": map[string]int{"page": 1, "per_page": 100, "count": count, "total_count": count, "total_pages": 1},
	})
}

// okPage answers one page of zones, and the total of all.
func okPage(w http.ResponseWriter, page []map[string]string, total int) {
	write(w, http.StatusOK, map[string]any{
		"success": true, "errors": []any{}, "result": page,
		"result_info": map[string]int{"count": len(page), "total_count": total},
	})
}

func fail(w http.ResponseWriter, status int, message string) {
	write(w, status, map[string]any{"success": false, "errors": []map[string]any{{"code": 1000, "message": message}}, "result": nil})
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		// The status is out already; the client sees a cut answer.
		slog.Default().Warn("cftest: writing an answer failed", "error", err)
	}
}
