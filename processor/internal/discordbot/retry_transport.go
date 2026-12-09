package discordbot

import (
	"io"
	"net/http"
	"time"
)

// retry502Backoff is the wait before each retry of a 502 Bad Gateway.
// discordgo retried a 502 up to three times; disgo's REST client retries
// only 429, so the bot's REST client restores the 502 retry in its transport.
var retry502Backoff = []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second}

// retry502Transport retries a 502 Bad Gateway response on idempotent
// requests (GET, HEAD, PUT, DELETE) whose body is absent or replayable.
// POST and PATCH are never retried, so a send that did reach Discord cannot
// be duplicated. Waits stop as soon as the request's context is done.
type retry502Transport struct {
	base    http.RoundTripper
	backoff []time.Duration
}

func newRetry502Transport(base http.RoundTripper) *retry502Transport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &retry502Transport{base: base, backoff: retry502Backoff}
}

func retryableMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

func (t *retry502Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	canRetry := retryableMethod(req.Method) &&
		(req.Body == nil || req.Body == http.NoBody || req.GetBody != nil)

	rs, err := t.base.RoundTrip(req)
	for attempt := 0; canRetry && err == nil && rs.StatusCode == http.StatusBadGateway && attempt < len(t.backoff); attempt++ {
		timer := time.NewTimer(t.backoff[attempt])
		select {
		case <-req.Context().Done():
			timer.Stop()
			rs.Body.Close()
			return nil, req.Context().Err()
		case <-timer.C:
		}

		next := req.Clone(req.Context())
		if req.GetBody != nil {
			body, berr := req.GetBody()
			if berr != nil {
				return rs, nil
			}
			next.Body = body
		}
		_, _ = io.Copy(io.Discard, rs.Body)
		rs.Body.Close()
		rs, err = t.base.RoundTrip(next)
	}
	return rs, err
}
