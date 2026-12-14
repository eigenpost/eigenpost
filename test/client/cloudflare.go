package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// cfRecord is one record as the fake keeps it: Cloudflare's fields, and its line in the zone file.
type cfRecord struct {
	ID, Type, Name, Content string
	Priority                uint16
	Data                    map[string]any
	Line                    string
}

// cloudflare is a fake of the parts of Cloudflare's API Eigenpost uses, for the zones in dir: each
// zone's records are <zone>.records, as run.sh writes them, and every change rewrites db.<zone> with
// the next serial, which the DNS server then serves.
type cloudflare struct {
	dir, token string
	mu         sync.Mutex
	zones      []string // the zones, their index their id
	records    map[string][]cfRecord
	next       int
}

// cmdCloudflare serves the fake on port 443 with a certificate for api.cloudflare.com, made here and
// written to CA_OUT for the test's clients to trust.
func cmdCloudflare(args []string) {
	if len(args) < 2 {
		fail("cloudflare DIR ZONE...")
	}
	cf := &cloudflare{dir: args[0], token: env("TOKEN"), zones: args[1:], records: map[string][]cfRecord{}}
	for _, zone := range cf.zones {
		cf.load(zone)
	}
	cert := selfSigned("api.cloudflare.com", env("CA_OUT"))
	srv := &http.Server{
		Addr:              ":443",
		Handler:           http.HandlerFunc(cf.serve),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: 10 * time.Second,
	}
	fail("%v", srv.ListenAndServeTLS("", ""))
}

// selfSigned is a certificate for name that is its own authority, written to file in PEM.
func selfSigned(name, file string) tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		fail("%v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: name},
		DNSNames:              []string{name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		fail("%v", err)
	}
	writeAside(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// writeAside writes the file aside and renames it into place, so no reader sees half of it.
func writeAside(file string, data []byte) {
	if err := os.WriteFile(file+".tmp", data, 0o644); err != nil {
		fail("%v", err)
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		fail("%v", err)
	}
}

// load reads the records already in zone's file, as an operator's zone has them before the install:
// "name [ttl] [IN] TYPE data" lines, names relative to the zone or absolute.
func (cf *cloudflare) load(zone string) {
	raw, err := os.ReadFile(filepath.Join(cf.dir, zone+".records"))
	if err != nil {
		fail("%v", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], ";") {
			continue
		}
		name, f := absolute(f[0], zone), f[1:]
		if len(f) > 0 && strings.Trim(f[0], "0123456789") == "" {
			f = f[1:]
		}
		if len(f) > 0 && f[0] == "IN" {
			f = f[1:]
		}
		if len(f) < 2 {
			fail("%s: a record line without data: %s", zone, line)
		}
		r := cfRecord{ID: cf.id(), Type: f[0], Name: name, Content: strings.Join(f[1:], " "), Line: line}
		if r.Type == "MX" {
			p, err := strconv.ParseUint(f[1], 10, 16)
			if err != nil || len(f) != 3 {
				fail("%s: %s", zone, line)
			}
			r.Priority, r.Content = uint16(p), strings.TrimSuffix(f[2], ".")
		}
		cf.records[zone] = append(cf.records[zone], r)
	}
}

// absolute is name in zone without the final dot.
func absolute(name, zone string) string {
	switch {
	case name == "@" || name == "":
		return zone
	case strings.HasSuffix(name, "."):
		return strings.TrimSuffix(name, ".")
	case name == zone || strings.HasSuffix(name, "."+zone):
		return name
	}
	return name + "." + zone
}

func (cf *cloudflare) id() string {
	cf.next++
	return fmt.Sprintf("rec%04d", cf.next)
}

func (cf *cloudflare) serve(w http.ResponseWriter, r *http.Request) {
	cf.mu.Lock()
	defer cf.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+cf.token {
		cfFail(w, http.StatusUnauthorized, "Invalid API Token")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/client/v4")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/user/tokens/verify":
		cfOK(w, map[string]string{"id": "sim", "status": "active"}, 1)
	case path == "/zones" && r.Method == http.MethodGet:
		out := []map[string]string{}
		for i, zone := range cf.zones {
			if n := r.URL.Query().Get("name"); n == "" || n == zone {
				out = append(out, map[string]string{"id": strconv.Itoa(i), "name": zone})
			}
		}
		cfOK(w, out, len(out))
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "settings":
		// A token limited to DNS, as an operator's should be.
		cfFail(w, http.StatusForbidden, "Unauthorized to access requested resource")
	case len(parts) >= 3 && parts[0] == "zones" && parts[2] == "dns_records":
		i, err := strconv.Atoi(parts[1])
		if err != nil || i < 0 || i >= len(cf.zones) {
			cfFail(w, http.StatusNotFound, "no such zone")
			return
		}
		zone := cf.zones[i]
		switch {
		case len(parts) == 3 && r.Method == http.MethodGet:
			cf.list(w, r, zone)
		case len(parts) == 3 && r.Method == http.MethodPost:
			cf.create(w, r, zone)
		case len(parts) == 4 && r.Method == http.MethodDelete:
			cf.delete(w, zone, parts[3])
		default:
			cfFail(w, http.StatusMethodNotAllowed, "not here")
		}
	default:
		cfFail(w, http.StatusNotFound, "no such route")
	}
}

// list answers the zone's records the query matches, all on one page.
func (cf *cloudflare) list(w http.ResponseWriter, r *http.Request, zone string) {
	q := r.URL.Query()
	out := []map[string]any{}
	for _, rec := range cf.records[zone] {
		switch {
		case q.Get("type") != "" && q.Get("type") != rec.Type,
			q.Get("name") != "" && q.Get("name") != rec.Name,
			q.Has("content.exact") && q.Get("content.exact") != rec.Content,
			q.Has("content.contains") && !strings.Contains(rec.Content, q.Get("content.contains")):
			continue
		}
		out = append(out, rec.answer())
	}
	cfOK(w, out, len(out))
}

func (r cfRecord) answer() map[string]any {
	out := map[string]any{"id": r.ID, "type": r.Type, "name": r.Name, "content": r.Content, "ttl": 1}
	if r.Type == "MX" {
		out["priority"] = r.Priority
	}
	if r.Data != nil {
		out["data"] = r.Data
	}
	return out
}

func (cf *cloudflare) create(w http.ResponseWriter, r *http.Request, zone string) {
	var in struct {
		Type     string         `json:"type"`
		Name     string         `json:"name"`
		Content  string         `json:"content"`
		Priority uint16         `json:"priority"`
		Data     map[string]any `json:"data"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		cfFail(w, http.StatusBadRequest, err.Error())
		return
	}
	rec := cfRecord{ID: cf.id(), Type: in.Type, Name: absolute(in.Name, zone), Content: in.Content, Priority: in.Priority}
	// As Cloudflare: SRV, CAA and TLSA are made from their data fields, and the content answered. A
	// number left out is 0, as libdns leaves out zeros.
	d := func(key string) any {
		if v, ok := in.Data[key]; ok {
			return v
		}
		return 0
	}
	switch in.Type {
	case "SRV":
		target := strings.TrimSuffix(fmt.Sprint(in.Data["target"]), ".")
		if target == "" {
			target = "."
		}
		rec.Data = map[string]any{"priority": d("priority"), "weight": d("weight"), "port": d("port"), "target": target}
		rec.Content = fmt.Sprintf("%v %v %s", d("weight"), d("port"), target)
	case "CAA":
		rec.Data = map[string]any{"flags": d("flags"), "tag": in.Data["tag"], "value": in.Data["value"]}
		rec.Content = fmt.Sprintf("%v %v %q", d("flags"), in.Data["tag"], fmt.Sprint(in.Data["value"]))
	case "TLSA":
		rec.Data = map[string]any{"usage": d("usage"), "selector": d("selector"), "matching_type": d("matching_type"), "certificate": in.Data["certificate"]}
		rec.Content = fmt.Sprintf("%v %v %v %v", d("usage"), d("selector"), d("matching_type"), in.Data["certificate"])
	}
	rec.Line = zoneLine(rec)
	cf.records[zone] = append(cf.records[zone], rec)
	cf.write(zone)
	fmt.Printf("added   %s\n", rec.Line)
	cfOK(w, rec.answer(), 1)
}

// zoneLine is the record as a zone file has it.
func zoneLine(r cfRecord) string {
	data := r.Content
	switch r.Type {
	case "CNAME", "NS":
		data += "."
	case "MX":
		data = fmt.Sprintf("%d %s.", r.Priority, r.Content)
	case "SRV":
		target := fmt.Sprint(r.Data["target"])
		if target != "." {
			target += "."
		}
		data = fmt.Sprintf("%v %v %v %s", r.Data["priority"], r.Data["weight"], r.Data["port"], target)
	case "TXT":
		data = txtStrings(r.Content)
	}
	return fmt.Sprintf("%s. IN %s %s", r.Name, r.Type, data)
}

// txtStrings is a TXT record's text, sent quoted or not, as zone file strings of at most 255 bytes.
func txtStrings(content string) string {
	text := content
	if t, err := strconv.Unquote(content); err == nil {
		text = t
	}
	var out []string
	for len(text) > 255 {
		out = append(out, strconv.Quote(text[:255]))
		text = text[255:]
	}
	return strings.Join(append(out, strconv.Quote(text)), " ")
}

func (cf *cloudflare) delete(w http.ResponseWriter, zone, id string) {
	list := cf.records[zone]
	i := slices.IndexFunc(list, func(r cfRecord) bool { return r.ID == id })
	if i < 0 {
		cfFail(w, http.StatusNotFound, "no such record")
		return
	}
	rec := list[i]
	cf.records[zone] = slices.Delete(list, i, i+1)
	cf.write(zone)
	fmt.Printf("deleted %s\n", rec.Line)
	cfOK(w, rec.answer(), 1)
}

var soaSerial = regexp.MustCompile(`(?m)^@ IN SOA ns\.sim\. hostmaster\.sim\. ([0-9]+) `)

// write rewrites the zone's records file, then its zone file with the serial after the one served,
// as run.sh's write_zone does.
func (cf *cloudflare) write(zone string) {
	var lines strings.Builder
	for _, r := range cf.records[zone] {
		lines.WriteString(r.Line + "\n")
	}
	writeAside(filepath.Join(cf.dir, zone+".records"), []byte(lines.String()))
	db := filepath.Join(cf.dir, "db."+zone)
	old, err := os.ReadFile(db)
	if err != nil {
		fail("%v", err)
	}
	m := soaSerial.FindSubmatch(old)
	if m == nil {
		fail("no serial in %s", db)
	}
	serial, err := strconv.Atoi(string(m[1]))
	if err != nil {
		fail("%v", err)
	}
	writeAside(db, fmt.Appendf(nil, "$ORIGIN %s.\n$TTL 60\n@ IN SOA ns.sim. hostmaster.sim. %d 60 60 600 60\n@ IN NS ns.sim.\n%s",
		zone, serial+1, lines.String()))
}

func cfOK(w http.ResponseWriter, result any, count int) {
	cfWrite(w, http.StatusOK, map[string]any{
		"success": true, "errors": []any{}, "result": result,
		"result_info": map[string]int{"page": 1, "per_page": 100, "count": count, "total_count": count, "total_pages": 1},
	})
}

func cfFail(w http.ResponseWriter, status int, message string) {
	cfWrite(w, status, map[string]any{"success": false, "errors": []map[string]any{{"code": 1000, "message": message}}, "result": nil})
}

func cfWrite(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		// The status is out already; the caller sees a cut answer.
		fmt.Fprintf(os.Stderr, "cloudflare: writing an answer: %v\n", err)
	}
}
