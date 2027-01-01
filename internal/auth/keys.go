// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"io"
	"net/http"
	"sync"
	"time"
)

// keysFor is how long an answer with a provider's keys is given again without
// asking. A token with a key nobody knows makes go-oidc fetch them, and anybody
// can send one. Two seconds are no matter for a key that is new: the provider
// shows it long before it signs.
const keysFor = 2 * time.Second

// keyFetch is the transport of a key set: one fetch in keysFor, however many
// tokens want one.
type keyFetch struct {
	next http.RoundTripper
	now  func() time.Time

	mu     sync.Mutex
	at     time.Time
	status int // 0 before the first answer
	header http.Header
	body   []byte
	err    error
}

// keysClient is c for a key set. c is left as it is.
func keysClient(c *http.Client, now func() time.Time) *http.Client {
	out := *c
	if out.Transport == nil {
		out.Transport = http.DefaultTransport
	}
	out.Transport = &keyFetch{next: out.Transport, now: now}
	return &out
}

// RoundTrip answers with the keys of a moment ago or asks for them.
func (k *keyFetch) RoundTrip(r *http.Request) (*http.Response, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if since := k.now().Sub(k.at); k.at.IsZero() || since < 0 || since >= keysFor {
		k.status, k.header, k.body, k.err = k.fetch(r)
		k.at = k.now()
	}
	if k.err != nil {
		return nil, k.err
	}
	return &http.Response{
		Status: http.StatusText(k.status), StatusCode: k.status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: k.header.Clone(), Body: io.NopCloser(bytes.NewReader(k.body)), ContentLength: int64(len(k.body)), Request: r,
	}, nil
}

func (k *keyFetch) fetch(r *http.Request) (int, http.Header, []byte, error) {
	resp, err := k.next.RoundTrip(r)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, resp.Header, body, err
}
