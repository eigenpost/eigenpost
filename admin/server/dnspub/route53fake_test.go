package dnspub

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeRoute53 is Route 53's API, as much as libdns/route53 uses: hosted
// zones by name, and listing and changing record sets. It takes requests
// signed with its one access key ID, unchecked otherwise.
type fakeRoute53 struct {
	t     *testing.T
	URL   string
	KeyID string
	mu    sync.Mutex
	zones map[string]map[r53Key]r53Set // zone ID → record sets
	names map[string]string            // zone ID → its name, with the final dot
}

type r53Key struct{ Name, Type string }

type r53Set struct {
	XMLName xml.Name   `xml:"ResourceRecordSet"`
	Name    string     `xml:"Name"`
	Type    string     `xml:"Type"`
	TTL     int64      `xml:"TTL"`
	Records []r53Value `xml:"ResourceRecords>ResourceRecord"`
}

type r53Value struct {
	Value string `xml:"Value"`
}

func newFakeRoute53(t *testing.T, zones ...string) *fakeRoute53 {
	t.Helper()
	f := &fakeRoute53{t: t, KeyID: "AKIAEXAMPLE00000", zones: map[string]map[r53Key]r53Set{}, names: map[string]string{}}
	for i, z := range zones {
		id := fmt.Sprintf("Z%d", i+1)
		f.zones[id], f.names[id] = map[r53Key]r53Set{}, z+"."
	}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// at is the values of the record set typ at name.
func (f *fakeRoute53) at(name, typ string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, sets := range f.zones {
		if s, ok := sets[r53Key{name + ".", typ}]; ok {
			var out []string
			for _, v := range s.Records {
				out = append(out, v.Value)
			}
			return out
		}
	}
	return nil
}

func (f *fakeRoute53) fail(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	fmt.Fprintf(w, `<ErrorResponse><Error><Type>Sender</Type><Code>%s</Code><Message>%s</Message></Error><RequestId>r1</RequestId></ErrorResponse>`, code, code)
}

func (f *fakeRoute53) reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "text/xml")
	if err := xml.NewEncoder(w).Encode(v); err != nil {
		f.t.Errorf("fake Route 53 answer: %v", err)
	}
}

func (f *fakeRoute53) serve(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Authorization"), "Credential="+f.KeyID+"/") {
		f.fail(w, http.StatusForbidden, "InvalidClientTokenId")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/2013-04-01/"), "/")
	if path == "hostedzonesbyname" {
		type zone struct {
			ID     string `xml:"Id"`
			Name   string `xml:"Name"`
			Ref    string `xml:"CallerReference"`
			Config struct {
				PrivateZone bool `xml:"PrivateZone"`
			} `xml:"Config"`
		}
		answer := struct {
			XMLName     xml.Name `xml:"ListHostedZonesByNameResponse"`
			HostedZones []zone   `xml:"HostedZones>HostedZone"`
			IsTruncated bool     `xml:"IsTruncated"`
			MaxItems    int      `xml:"MaxItems"`
		}{MaxItems: 1}
		for id, name := range f.names {
			if name == r.URL.Query().Get("dnsname") {
				answer.HostedZones = append(answer.HostedZones, zone{ID: "/hostedzone/" + id, Name: name, Ref: id})
			}
		}
		f.reply(w, answer)
		return
	}
	id, ok := strings.CutPrefix(path, "hostedzone/")
	id, ok2 := strings.CutSuffix(id, "/rrset")
	sets, ok3 := f.zones[id]
	if !ok || !ok2 || !ok3 {
		f.fail(w, http.StatusNotFound, "NoSuchHostedZone")
		return
	}
	switch r.Method {
	case http.MethodGet:
		answer := struct {
			XMLName     xml.Name `xml:"ListResourceRecordSetsResponse"`
			Sets        []r53Set `xml:"ResourceRecordSets>ResourceRecordSet"`
			IsTruncated bool     `xml:"IsTruncated"`
			MaxItems    int      `xml:"MaxItems"`
		}{MaxItems: 1000}
		for _, s := range sets {
			answer.Sets = append(answer.Sets, s)
		}
		slices.SortFunc(answer.Sets, func(a, b r53Set) int { return strings.Compare(a.Name+a.Type, b.Name+b.Type) })
		f.reply(w, answer)
	case http.MethodPost:
		var in struct {
			Changes []struct {
				Action string `xml:"Action"`
				Set    r53Set `xml:"ResourceRecordSet"`
			} `xml:"ChangeBatch>Changes>Change"`
		}
		if err := xml.NewDecoder(r.Body).Decode(&in); err != nil {
			f.fail(w, http.StatusBadRequest, "InvalidInput")
			return
		}
		for _, c := range in.Changes {
			key := r53Key{strings.ToLower(c.Set.Name), c.Set.Type}
			switch c.Action {
			case "UPSERT", "CREATE":
				c.Set.Name = key.Name
				sets[key] = c.Set
			case "DELETE":
				delete(sets, key)
			}
		}
		f.reply(w, struct {
			XMLName xml.Name `xml:"ChangeResourceRecordSetsResponse"`
			ID      string   `xml:"ChangeInfo>Id"`
			Status  string   `xml:"ChangeInfo>Status"`
			At      string   `xml:"ChangeInfo>SubmittedAt"`
		}{ID: "/change/C1", Status: "INSYNC", At: "2026-12-14T00:00:00Z"})
	}
}

// useRoute53 points the AWS SDK at f, away from any AWS configuration on
// this machine, until the test ends. Not for parallel tests.
func useRoute53(t *testing.T, f *fakeRoute53) {
	t.Setenv("AWS_ENDPOINT_URL_ROUTE_53", f.URL)
	t.Setenv("AWS_CONFIG_FILE", t.TempDir()+"/none")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", t.TempDir()+"/none")
	t.Setenv("AWS_PROFILE", "")
}
