// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// However many tokens with a key nobody knows are sent, the provider is asked
// once in two seconds, also while it does not answer.
func TestKeysAreFetchedOnceForMany(t *testing.T) {
	asked, down := 0, false
	now := time.Now()
	c := keysClient(&http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		asked++
		if down {
			return nil, errors.New("no answer")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Cache-Control": {"max-age=300"}}, Body: io.NopCloser(strings.NewReader("the keys"))}, nil
	})}, func() time.Time { return now })
	get := func() string {
		t.Helper()
		resp, err := c.Get("https://account.example/keys")
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "max-age=300" {
			t.Fatal(resp.StatusCode, resp.Header, err)
		}
		return string(b)
	}
	for range 100 {
		if got := get(); got != "the keys" {
			t.Fatalf("got %q", got)
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
	now, down = now.Add(2*time.Second), true
	for range 100 {
		if got := get(); got != "" {
			t.Fatalf("got %q while it is away", got)
		}
	}
	if asked != 2 {
		t.Errorf("asked %d times while it is away", asked)
	}
	now, down = now.Add(2*time.Second), false
	if got := get(); got != "the keys" || asked != 3 {
		t.Errorf("after that: %q, asked %d times", got, asked)
	}
}
