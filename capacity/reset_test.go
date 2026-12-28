package capacity

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const scheduled = `{"schemaVersion":"1.0","freshness":"fresh","dataAsOf":"2026-12-27T23:30:30.819Z",
"globalRadar":{"level":"scheduled","verificationStatus":"primary_verified","expectedAt":"2026-12-28T00:00:00.000Z",
"lastSuccessfulCheckAt":"2026-12-27T23:30:30.819Z","sourceUrl":"https://x.com/thsottiaux/status/2136995950824673692"}}`

func TestAnnouncedReset(t *testing.T) {
	deadline := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	now := deadline.Add(-time.Minute)
	n := parseReset([]byte(scheduled), now)
	if n == nil || !n.ExpectedAt.Equal(deadline) || n.current(deadline) {
		t.Fatal("expected the public notice only before the announced deadline")
	}
	for _, change := range [][2]string{
		{"scheduled", "confirmed"}, {"scheduled", "possible"}, {"primary_verified", "secondary"},
		{"fresh\"", "stale\""}, {"23:30", "19:30"}, {"23:30:30", "23:59:59"},
		{"2026-12-28", "2026-12-27"}, {"x.com", "x.com.example.org"}, {"1.0", "2.0"},
		{"globalRadar", "activeBankedReset"}, {"expectedAt", "lastReset"}, {"{", ""},
	} {
		if parseReset([]byte(strings.ReplaceAll(scheduled, change[0], change[1])), now) != nil {
			t.Errorf("accepted %v", change)
		}
	}
}

type publicTransport func(*http.Request) (*http.Response, error)

func (send publicTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return send(r)
}

func TestPublicRequest(t *testing.T) {
	for _, code := range []int{200, 302, 503} {
		calls := 0
		transport := publicTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != resetFeed || r.Method != "GET" || r.Body != nil || len(r.Header) != 2 ||
				r.Header.Get("User-Agent") == "" || r.Header.Get("Accept") != "application/json" {
				t.Fatal("unexpected public request")
			}
			now := time.Now().UTC()
			body := strings.ReplaceAll(scheduled, "2026-12-27T23:30:30.819Z", now.Format(time.RFC3339))
			body = strings.ReplaceAll(body, "2026-12-28T00:00:00.000Z", now.Add(time.Hour).Format(time.RFC3339))
			return &http.Response{StatusCode: code, Header: http.Header{"Location": {"https://example.com"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if (fetchReset(context.Background(), transport) != nil) != (code == 200) || calls != 1 {
			t.Errorf("incorrect handling of %d", code)
		}
	}
}

func TestReaderNoticeExpiry(t *testing.T) {
	snapshot := snapshotForTest()
	s, _ := NewServer(testToken, func(context.Context) (Snapshot, error) { return snapshot, nil })
	if err := s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		r := httptest.NewRequest("GET", "/v1/allowances", nil)
		r.Header.Set("Authorization", "Bearer "+testToken)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	original := read()
	now := time.Now()
	s.reset = &resetNotice{ExpectedAt: now.Add(time.Hour), AsOf: now, Source: "https://x.com/thsottiaux/status/123", Tracker: resetFeed}
	var result struct {
		Reset *resetNotice `json:"next_codex_reset"`
	}
	if json.Unmarshal([]byte(read()), &result) != nil || result.Reset == nil || result.Reset.Source != s.reset.Source {
		t.Fatal("missing source")
	}
	s.reset.AsOf = now.Add(-resetMaxAge)
	if read() != original {
		t.Fatal("stale notice changed allowance response")
	}
	s.reset.AsOf = now
	s.reset.ExpectedAt = now
	if read() != original {
		t.Fatal("expired notice changed allowance response")
	}
}
