package timetable

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Raindancer118/nak-api/internal/client"
	"github.com/Raindancer118/nak-api/internal/stundenplan"
)

const (
	maintenancePage = "<!DOCTYPE html>\n<html lang=\"de\"><head><title>Wartung</title></head><body><h1>Wartungsarbeiten</h1></body></html>"
	loginPage       = "<!DOCTYPE html>\n<html><body><form action=\"/login\" method=\"post\"><input name=\"user\"><input type=\"password\" name=\"pass\"></form></body></html>"
	emptyCalendar   = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//sked.de\r\nEND:VCALENDAR\r\n"
	oneEvent        = "BEGIN:VEVENT\r\nUID:x\r\nSUMMARY:V I100 Test\r\nDTSTART:20260101T080000Z\r\nDTEND:20260101T090000Z\r\nEND:VEVENT\r\n"
)

func TestParseICSRejectsWhatIsNoCompleteCalendar(t *testing.T) {
	full, err := os.ReadFile("testdata/zenturie.ics")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		data string
		want error
	}{
		"empty answer":            {"", ErrNotCalendar},
		"whitespace only":         {" \r\n\r\n", ErrNotCalendar},
		"maintenance page":        {maintenancePage, ErrNotCalendar},
		"login page":              {loginPage, ErrNotCalendar},
		"page quoting a calendar": {"<html><body><pre>\n" + emptyCalendar + "</pre></body></html>", ErrNotCalendar},
		"events without calendar": {oneEvent, ErrNotCalendar},
		"cut off in the header":   {"BEGIN:VCALENDAR\r\nVERSION:2.0\r\n", ErrTruncated},
		"cut off in an event":     {string(full[:len(full)/2]), ErrTruncated},
		"cut off between events":  {"BEGIN:VCALENDAR\r\n" + oneEvent, ErrTruncated},
		"cut off in the last line": {
			strings.TrimSuffix(emptyCalendar, "DAR\r\n"), ErrTruncated},
		"event left open": {"BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\nEND:VCALENDAR\r\n", ErrTruncated},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			evs, err := ParseICS(c.data)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if evs != nil {
				t.Errorf("events = %v, want none next to an error", evs)
			}
		})
	}
}

func TestParseICSAcceptsCompleteCalendars(t *testing.T) {
	one := "BEGIN:VCALENDAR\r\n" + oneEvent + "END:VCALENDAR\r\n"
	cases := map[string]struct {
		data string
		n    int
	}{
		"no events":            {emptyCalendar, 0},
		"no final line break":  {strings.TrimSpace(emptyCalendar), 0},
		"CRLF":                 {one, 1},
		"LF":                   {strings.ReplaceAll(one, "\r\n", "\n"), 1},
		"BOM":                  {"\ufeff" + one, 1},
		"leading blank lines":  {"\r\n \r\n" + one, 1},
		"BOM and blank lines":  {"\ufeff\r\n  " + one, 1},
		"trailing blank lines": {one + "\r\n \r\n", 1},
		"lower case":           {strings.Replace(strings.Replace(one, "BEGIN:VCALENDAR", "begin:vcalendar", 1), "END:VCALENDAR", "end:vcalendar", 1), 1},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			evs, err := ParseICS(c.data)
			if err != nil || len(evs) != c.n {
				t.Fatalf("err = %v, events = %d, want %d", err, len(evs), c.n)
			}
		})
	}
}

// fetchAnswering runs Fetch against a CIS whose files I23a_6.ics and I23a_7.ics
// have the given content.
func fetchAnswering(t *testing.T, contentType, first, second string) ([]Event, []string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case stundenplan.PagePath:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(`<html><body><ul class="ce-uploads">` +
				`<li><a href="/x/I23a_6.ics"><span class="ce-uploads-fileName">I23a_6.ics</span></a></li>` +
				`<li><a href="/x/I23a_7.ics"><span class="ce-uploads-fileName">I23a_7.ics</span></a></li></ul></body></html>`))
		case "/x/I23a_6.ics":
			w.Header().Set("Content-Type", "text/calendar")
			w.Write([]byte(first))
		case "/x/I23a_7.ics":
			w.Header().Set("Content-Type", contentType)
			w.Write([]byte(second))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := client.NewWith(client.Options{BaseURL: srv.URL, SessionDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return Fetch(c, "I23a")
}

func TestFetchFailsWhenOneFileIsNoCalendar(t *testing.T) {
	good := "BEGIN:VCALENDAR\r\n" + oneEvent + "END:VCALENDAR\r\n"
	cases := map[string]struct {
		contentType, body string
		want              error
	}{
		"maintenance page":       {"text/html; charset=utf-8", maintenancePage, ErrNotCalendar},
		"login page":             {"text/html; charset=utf-8", loginPage, client.ErrNotLoggedIn},
		"login page as calendar": {"text/calendar", loginPage, ErrNotCalendar},
		"cut off":                {"text/calendar", "BEGIN:VCALENDAR\r\n" + oneEvent, ErrTruncated},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			evs, files, err := fetchAnswering(t, c.contentType, good, c.body)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if errors.Is(err, ErrNoPlan) {
				t.Error("must not look like 'no plan published', callers show that as an empty timetable")
			}
			if !strings.Contains(err.Error(), "I23a_7.ics") {
				t.Errorf("error does not name the file: %v", err)
			}
			if evs != nil || files != nil {
				t.Errorf("partial result next to the error: %v %v", evs, files)
			}
		})
	}
}

func TestFetchEmptyCalendarIsAValidPlan(t *testing.T) {
	evs, files, err := fetchAnswering(t, "text/calendar", emptyCalendar, emptyCalendar)
	if err != nil || len(evs) != 0 || len(files) != 2 {
		t.Fatalf("err = %v, events = %d, files = %v", err, len(evs), files)
	}
}
