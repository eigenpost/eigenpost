package dnspub

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/digitalocean/godo"
	"github.com/libdns/libdns"
)

// digitalOceanAPI is where DigitalOcean's API is; a test answers from its
// own.
var digitalOceanAPI = "https://api.digitalocean.com/"

// digitalOcean is DigitalOcean's DNS through godo, with each record's
// priority, weight, port, flags and tag, which libdns/digitalocean drops.
type digitalOcean struct {
	client *godo.Client
}

func newDigitalOcean(token string, client *http.Client) (*digitalOcean, error) {
	c, err := godo.New(client, godo.SetBaseURL(digitalOceanAPI), godo.SetRequestHeaders(map[string]string{"Authorization": "Bearer " + token}))
	if err != nil {
		return nil, fmt.Errorf("dnspub: DigitalOcean: %w", err)
	}
	return &digitalOcean{client: c}, nil
}

// records is every record of zone as DigitalOcean lists it, all pages.
func (p *digitalOcean) records(ctx context.Context, zone string) ([]godo.DomainRecord, error) {
	opt := &godo.ListOptions{PerPage: 200}
	var out []godo.DomainRecord
	for {
		list, resp, err := p.client.Domains.Records(ctx, strings.TrimSuffix(zone, "."), opt)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
		if resp.Links == nil || resp.Links.IsLastPage() {
			return out, nil
		}
		page, err := resp.Links.CurrentPage()
		if err != nil {
			return nil, err
		}
		opt.Page = page + 1
	}
}

// fromGodo is r as libdns types it.
func fromGodo(r godo.DomainRecord) (libdns.Record, error) {
	data := r.Data
	switch r.Type {
	case "MX":
		data = fmt.Sprintf("%d %s", r.Priority, r.Data)
	case "SRV":
		data = fmt.Sprintf("%d %d %d %s", r.Priority, r.Weight, r.Port, r.Data)
	case "CAA":
		data = fmt.Sprintf("%d %s %q", r.Flags, r.Tag, r.Data)
	}
	return libdns.RR{Name: r.Name, Type: r.Type, Data: data, TTL: time.Duration(r.TTL) * time.Second}.Parse()
}

// toGodo is rec as DigitalOcean takes it.
func toGodo(rec libdns.Record) (*godo.DomainRecordEditRequest, error) {
	rr := rec.RR()
	req := &godo.DomainRecordEditRequest{Name: rr.Name, Type: rr.Type, Data: rr.Data, TTL: int(rr.TTL.Seconds())}
	typed, err := rr.Parse()
	if err != nil {
		return nil, err
	}
	switch t := typed.(type) {
	case libdns.MX:
		req.Priority, req.Data = int(t.Preference), t.Target
	case libdns.SRV:
		req.Priority, req.Weight, req.Port, req.Data = int(t.Priority), int(t.Weight), int(t.Port), t.Target
	case libdns.CAA:
		req.Flags, req.Tag, req.Data = int(t.Flags), t.Tag, t.Value
	}
	return req, nil
}

func (p *digitalOcean) GetRecords(ctx context.Context, zone string) ([]libdns.Record, error) {
	list, err := p.records(ctx, zone)
	if err != nil {
		return nil, err
	}
	out := make([]libdns.Record, 0, len(list))
	for _, r := range list {
		rec, err := fromGodo(r)
		if err != nil {
			return nil, fmt.Errorf("dnspub: DigitalOcean's %s %s: %w", r.Type, r.Name, err)
		}
		out = append(out, rec)
	}
	return out, nil
}

func (p *digitalOcean) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	var done []libdns.Record
	for _, rec := range recs {
		req, err := toGodo(rec)
		if err != nil {
			return done, err
		}
		if _, _, err := p.client.Domains.CreateRecord(ctx, strings.TrimSuffix(zone, "."), req); err != nil {
			return done, err
		}
		done = append(done, rec)
	}
	return done, nil
}

// DeleteRecords deletes by ID each of the zone's records equal to one of
// recs.
func (p *digitalOcean) DeleteRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	list, err := p.records(ctx, zone)
	if err != nil {
		return nil, err
	}
	name := normalName(zone)
	var done []libdns.Record
	for _, r := range list {
		rec, err := fromGodo(r)
		if err != nil {
			return done, fmt.Errorf("dnspub: DigitalOcean's %s %s: %w", r.Type, r.Name, err)
		}
		have := fromZone(rec, name)
		if !slices.ContainsFunc(recs, func(want libdns.Record) bool { return fromZone(want, name) == have }) {
			continue
		}
		if _, err := p.client.Domains.DeleteRecord(ctx, name, r.ID); err != nil {
			return done, err
		}
		done = append(done, rec)
	}
	return done, nil
}
