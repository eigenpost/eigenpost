package calendar

import (
	"sort"
	"time"

	"github.com/emersion/go-ical"
)

// MaxPreviews is how many events of a calendar file a preview lists.
const MaxPreviews = 50

// Preview is one event of a calendar file read before it is added: its first occurrence,
// with times as Event gives them.
type Preview struct {
	Title    string  `json:"title"`
	Start    string  `json:"start"`
	End      string  `json:"end"`
	AllDay   bool    `json:"allDay"`
	TimeZone *string `json:"timeZone"`
	Location string  `json:"location"`
	Repeats  bool    `json:"repeats"`
}

// Previews reads a calendar file's events in start order, at most MaxPreviews of them, and
// how many more there are. It fails with ErrNotACalendar when the file isn't iCalendar or
// holds no event that reads.
func Previews(body []byte) ([]Preview, int, error) {
	cal, err := ParseFile(body)
	if err != nil {
		return nil, 0, err
	}
	type dated struct {
		at      time.Time
		preview Preview
	}
	var all []dated
	objects, _ := splitObjects(cal)
	for _, o := range objects {
		if !o.onlyEvents() {
			continue
		}
		s, err := readSeries(o.calendar(cal))
		if err != nil {
			continue
		}
		occ, ok := s.firstOccurrence()
		if !ok {
			continue
		}
		all = append(all, dated{at: occ.start.t, preview: Preview{
			Title:    text(occ.comp, ical.PropSummary),
			Start:    occ.start.apiString(),
			End:      occ.end.apiString(),
			AllDay:   occ.start.allDay,
			TimeZone: occ.start.zoneName(),
			Location: text(occ.comp, ical.PropLocation),
			Repeats:  s.repeating(),
		}})
	}
	if len(all) == 0 {
		return nil, 0, ErrNotACalendar
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
	out := make([]Preview, 0, min(len(all), MaxPreviews))
	for _, d := range all[:min(len(all), MaxPreviews)] {
		out = append(out, d.preview)
	}
	return out, len(all) - len(out), nil
}

// firstOccurrence is the series' earliest occurrence; false when it has none that reads.
func (s *series) firstOccurrence() (occurrence, bool) {
	far := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	to := far
	if s.repeating() {
		// Only up to the rule's first time: a long rule isn't expanded to its end.
		if start, end, err := span(s.master, s.cal); err == nil {
			if set, err := s.recurrence(start); err == nil {
				if t, ok := set.Iterator()(); ok {
					to = t.Add(end.t.Sub(start.t) + time.Nanosecond)
				}
			}
		}
	}
	occ, err := s.expand(time.Time{}, to)
	if err == nil && len(occ) == 0 && !to.Equal(far) {
		// The first time was moved later by an exception: look further.
		occ, err = s.expand(time.Time{}, far)
	}
	if err != nil || len(occ) == 0 {
		return occurrence{}, false
	}
	return occ[0], true
}
