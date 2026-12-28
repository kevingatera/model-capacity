package capacity

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"time"
)

const resetFeed = "https://nextreset.org/api/v1/status.json"
const resetMaxAge = 2 * time.Hour

var announcementURL = regexp.MustCompile(`^https://x\.com/thsottiaux/status/[0-9]{1,20}$`)

// Only the reader response carries this notice. It cannot enter account routing.
type resetNotice struct {
	Status      string    `json:"status"`
	Eligibility string    `json:"eligibility"`
	ExpectedAt  time.Time `json:"expected_at"`
	AsOf        time.Time `json:"as_of"`
	Source      string    `json:"source_url"`
	Tracker     string    `json:"tracker_url"`
}

func (n *resetNotice) current(now time.Time) bool {
	return n != nil && n.ExpectedAt.After(now) && !n.AsOf.After(now) && now.Sub(n.AsOf) < resetMaxAge
}

func parseReset(data []byte, now time.Time) *resetNotice {
	var status struct {
		SchemaVersion string
		DataAsOf      time.Time
		Freshness     string
		GlobalRadar   struct {
			Level, VerificationStatus, SourceURL string
			ExpectedAt, LastSuccessfulCheckAt    time.Time
		}
	}
	if json.Unmarshal(data, &status) != nil || status.SchemaVersion != "1.0" || status.Freshness != "fresh" {
		return nil
	}
	radar := status.GlobalRadar
	if radar.Level != "scheduled" || radar.VerificationStatus != "primary_verified" ||
		!announcementURL.MatchString(radar.SourceURL) || radar.LastSuccessfulCheckAt.After(now) || status.DataAsOf.After(now) {
		return nil
	}
	asOf := status.DataAsOf
	if radar.LastSuccessfulCheckAt.Before(asOf) {
		asOf = radar.LastSuccessfulCheckAt
	}
	notice := &resetNotice{
		Status: "announced", Eligibility: "unconfirmed",
		ExpectedAt: radar.ExpectedAt, AsOf: asOf, Source: radar.SourceURL, Tracker: resetFeed,
	}
	if !notice.current(now) {
		return nil
	}
	return notice
}

// The public request never uses a reader request, collector client or bearer token.
func fetchReset(ctx context.Context, transport http.RoundTripper) *resetNotice {
	client := http.Client{Transport: transport, Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, resetFeed, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ModelCapacity/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	return parseReset(data, time.Now())
}
