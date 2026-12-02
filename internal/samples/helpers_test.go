// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"sync"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// memRecords is the table in memory.
type memRecords struct {
	mu   sync.Mutex
	rows map[[2]string]Sample
	// saves counts the writes.
	saves int
}

func newRecords() *memRecords { return &memRecords{rows: map[[2]string]Sample{}} }

func (m *memRecords) List(_ context.Context, model string) ([]Sample, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Sample
	for k, s := range m.rows {
		if k[0] == model {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Voice < out[j].Voice })
	return out, nil
}

func (m *memRecords) Get(_ context.Context, model, voice string) (Sample, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.rows[[2]string{model, voice}]; ok {
		return s, nil
	}
	return Sample{}, ErrNotFound
}

func (m *memRecords) Save(_ context.Context, s Sample) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[[2]string{s.Model, s.Voice}] = s
	m.saves++
	return nil
}

func (m *memRecords) Delete(_ context.Context, model, voice string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, [2]string{model, voice})
	return nil
}

// Real bytes of each type framy serves: only the first bytes decide.
var (
	mp3 = append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), make([]byte, 64)...)
	wav = append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 64)...)
	m4a = append([]byte("\x00\x00\x00\x1cftypM4A \x00\x00\x00\x00"), make([]byte, 64)...)
)

// maker is a server of the makers' files and lists, with the hits it saw.
type maker struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string]func(http.ResponseWriter, *http.Request)
	hits  map[string]int
}

func newMaker(t *testing.T) *maker {
	t.Helper()
	m := &maker{files: map[string]func(http.ResponseWriter, *http.Request){}, hits: map[string]int{}}
	m.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.hits[r.URL.Path]++
		h := m.files[r.URL.Path]
		m.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(m.Close)
	return m
}

func (m *maker) serve(path string, body []byte) {
	m.handle(path, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
}

func (m *maker) handle(path string, h func(http.ResponseWriter, *http.Request)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[path] = h
}

func (m *maker) hit(path string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hits[path]
}

// client reaches the maker's server whatever host a URL names, as a test
// of the makers' public hosts needs: the path and the query stay.
func (m *maker) client() *http.Client {
	base, _ := url.Parse(m.URL)
	tr := m.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	return &http.Client{Transport: rewrite{next: tr, to: base}}
}

type rewrite struct {
	next http.RoundTripper
	to   *url.URL
}

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = r.to.Scheme, r.to.Host
	return r.next.RoundTrip(req)
}

// speechModel is a voice model of the catalog with these voices.
func speechModel(id string, voices ...string) catalog.Model {
	values := make([]any, len(voices))
	for i, v := range voices {
		values[i] = v
	}
	voice := catalog.Param{Type: catalog.Enum, Values: values}
	if len(voices) == 0 {
		voice = catalog.Param{Type: catalog.Text}
	}
	return catalog.Model{
		ID: id, Kind: catalog.Speech, Name: id,
		Offers: []catalog.Offer{{
			ID: "openrouter:" + id, ModelID: id, Provider: catalog.OpenRouter, ProviderModelID: id, Kind: catalog.Speech,
			Params: map[string]catalog.Param{"voice": voice},
			Routes: []catalog.Route{{Provider: "up", Prices: []catalog.Price{{Billable: catalog.InputText, Unit: catalog.UnitCharacter, CostUSD: 0.00001}}}},
		}},
	}
}

func sum(b []byte) [32]byte { return sha256.Sum256(b) }

func hexSum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
