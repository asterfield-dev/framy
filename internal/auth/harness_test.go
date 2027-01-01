// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/framy/internal/config"
	"github.com/asterfield-dev/framy/internal/web"
)

// testClock moves only when told to. It starts at the real time, since
// PostgreSQL and the JWT library have their own ideas of now.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock() *testClock { return &testClock{t: time.Now().Truncate(time.Second)} }

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// memSessions is Sessions in memory, with a count of the lookups and a hook
// to stop one half way.
type memSessions struct {
	mu      sync.Mutex
	rows    map[[32]byte]Session
	devices map[[32]byte]DeviceLogin
	// approved has, for an approved device sign-in, the session that let it
	// in, accounts who each account last signed in as, events the events
	// taken, and outs and outPeople up to when a sign-in opens nothing.
	approved  map[[32]byte]Session
	accounts  map[string]memAccount
	events    map[string]bool
	outs      []memOut
	outPeople map[int64]time.Time
	// putOut are the site's sessions ended by DeleteID and DeleteUser.
	putOut map[[32]byte]bool
	// works are the people who made something here.
	works   map[int64]bool
	lookups int
	extends int
	used    int
	ids     int
	err     error
	// inLookup, when set, is called after a lookup read its row and before it
	// answers.
	inLookup func()
}

func newMemSessions() *memSessions {
	return &memSessions{
		rows: map[[32]byte]Session{}, devices: map[[32]byte]DeviceLogin{},
		approved: map[[32]byte]Session{}, accounts: map[string]memAccount{}, events: map[string]bool{}, outPeople: map[int64]time.Time{},
		putOut: map[[32]byte]bool{},
	}
}

// memAccount is a row of asterfield_person, memOut one of asterfield_out.
type memAccount struct {
	user      int64
	telegrams []int64
	version   int64
	told      time.Time
}

// newer is whether the row is newer than what was said as version at a time.
func (a memAccount) newer(version int64, at time.Time) bool {
	return a.version > version || a.version == version && a.told.After(at)
}

type memOut struct {
	sub, sid string
	main     int64
	at       time.Time
}

func (m *memSessions) SignIn(_ context.Context, in AccountSignIn, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return false, m.err
	}
	if m.signedOut(in.Sub, in.SID, in.UserID, in.At) {
		return false, ErrSignedOut
	}
	was, known := m.accounts[in.Sub]
	if was.version > in.Version {
		return false, ErrSignedOut
	}
	is := memAccount{user: in.UserID, telegrams: append([]int64{in.UserID}, in.Also...), version: in.Version, told: in.At}
	if was.newer(in.Version, in.At) {
		is.telegrams, is.version, is.told = was.telegrams, was.version, was.told
	}
	m.accounts[in.Sub] = is
	m.end(in.At, func(s Session) bool { return s.Sub == in.Sub && s.UserID != in.UserID })
	return known && was.user != in.UserID || !known && slices.ContainsFunc(in.Also, func(id int64) bool { return m.works[id] }), nil
}

func (m *memSessions) Apply(_ context.Context, e AccountEvent, _ time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return 0, m.err
	}
	if m.events[e.ID] {
		return 0, nil
	}
	m.events[e.ID] = true
	who, known := m.accounts[e.Sub]
	switch e.Kind {
	case EventIdentities:
		if who.newer(e.Version, e.At) {
			return 0, nil
		}
		m.outs = append(m.outs, memOut{sub: e.Sub, main: e.UserID, at: e.At})
		if !known {
			return 0, nil
		}
		who.telegrams, who.version, who.told = e.Telegrams, e.Version, e.At
		m.accounts[e.Sub] = who
		return m.end(e.At, func(s Session) bool { return s.Sub == e.Sub && s.UserID != e.UserID }), nil
	case EventMerged:
		m.outs = append(m.outs, memOut{sub: e.From, at: e.At})
		for _, rows := range []map[[32]byte]Session{m.rows, m.approved} {
			for h, s := range rows {
				if s.Sub == e.From {
					s.Sub = e.Sub
					rows[h] = s
				}
			}
		}
		if from, ok := m.accounts[e.From]; ok {
			is := memAccount{user: from.user, telegrams: e.Telegrams, version: e.Version, told: e.At}
			if who.newer(e.Version, e.At) {
				is.telegrams, is.version, is.told = who.telegrams, who.version, who.told
			}
			m.accounts[e.Sub] = is
			delete(m.accounts, e.From)
		}
		return 0, nil
	}
	m.outs = append(m.outs, memOut{sub: e.Sub, sid: e.SID, at: e.At})
	var people []int64
	if e.Kind == EventLogout && e.SID == "" {
		people = slices.Concat(who.telegrams, e.Telegrams)
		for _, id := range people {
			m.outPeople[id] = e.At
		}
	}
	if e.Kind == EventDeleted || e.Disconnected {
		delete(m.accounts, e.Sub)
	}
	at := e.At
	if e.SID != "" {
		at = time.Unix(1<<40, 0)
	}
	if e.Own {
		for h, s := range m.rows {
			if s.Sub == e.Sub && s.SID == e.SID && s.Kind == KindSite {
				delete(m.rows, h)
			}
		}
		return 0, nil
	}
	return m.end(at, func(s Session) bool {
		return slices.Contains(people, s.UserID) || s.Sub == e.Sub && (e.SID == "" || s.SID == e.SID)
	}), nil
}

// signedOut is notSignedOut.
func (m *memSessions) signedOut(sub, sid string, user int64, began time.Time) bool {
	before := func(at time.Time) bool { return !began.Truncate(time.Second).After(at) }
	if at, ok := m.outPeople[user]; ok && before(at) {
		return true
	}
	return sub != "" && slices.ContainsFunc(m.outs, func(o memOut) bool {
		return o.sub == sub && (o.sid == "" && o.main != user && before(o.at) || o.sid != "" && o.sid == sid)
	})
}

func (m *memSessions) end(at time.Time, which func(Session) bool) (n int64) {
	for h, s := range m.rows {
		if which(s) && s.began().Truncate(time.Second).Compare(at) <= 0 {
			delete(m.rows, h)
			n++
		}
	}
	for h, s := range m.approved {
		if which(s) && s.began().Truncate(time.Second).Compare(at) <= 0 {
			delete(m.devices, h)
			delete(m.approved, h)
		}
	}
	return n
}

func (m *memSessions) Account(_ context.Context, hash [32]byte) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return "", false, m.err
	}
	s := m.rows[hash]
	return s.IDToken, s.Sub != "", nil
}

func (m *memSessions) Create(_ context.Context, s Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if m.signedOut(s.Sub, s.SID, s.UserID, s.began()) {
		return ErrSignedOut
	}
	if last, ok := m.accounts[s.Sub]; ok && last.user != s.UserID {
		return ErrSignedOut
	}
	m.store(s)
	return nil
}

// store keeps s with a public id of its own, as the database's default
// gives one.
func (m *memSessions) store(s Session) {
	m.ids++
	s.ID = fmt.Sprintf("00000000-0000-4000-8000-%012x", m.ids)
	m.rows[s.Hash] = s
}

func (m *memSessions) Used(_ context.Context, hash [32]byte, now, expires time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return false, m.err
	}
	m.used++
	s, ok := m.rows[hash]
	if !ok || !s.Expires.After(now) {
		return false, nil
	}
	s.LastUsed = now
	if expires.After(s.Expires) {
		s.Expires = expires
	}
	m.rows[hash] = s
	return true, nil
}

func (m *memSessions) List(_ context.Context, userID int64, now time.Time) ([]Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	var out []Session
	for _, s := range m.rows {
		if s.UserID == userID && s.Expires.After(now) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memSessions) DeleteID(_ context.Context, userID int64, id string) ([32]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return [32]byte{}, false, m.err
	}
	for h, s := range m.rows {
		if s.UserID == userID && s.ID == id {
			delete(m.rows, h)
			m.putOut[h] = s.Kind == KindSite
			return h, true, nil
		}
	}
	return [32]byte{}, false, nil
}

func (m *memSessions) StartDevice(_ context.Context, d DeviceLogin) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	for h, o := range m.devices {
		if !o.Expires.After(d.Created) {
			delete(m.devices, h)
		}
	}
	for _, o := range m.devices {
		if o.UserHash == d.UserHash {
			return ErrUserCodeTaken
		}
	}
	d.State = DevicePending
	m.devices[d.DeviceHash] = d
	return nil
}

func (m *memSessions) FindDevice(_ context.Context, userHash [32]byte, now time.Time) (DeviceLogin, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return DeviceLogin{}, false, m.err
	}
	for _, d := range m.devices {
		if d.UserHash == userHash && d.Expires.After(now) {
			return d, true, nil
		}
	}
	return DeviceLogin{}, false, nil
}

func (m *memSessions) AnswerDevice(_ context.Context, userHash [32]byte, by Session, approve bool, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return false, m.err
	}
	for k, d := range m.devices {
		if d.UserHash == userHash && d.State == DevicePending && d.Expires.After(now) {
			s, ok := m.rows[by.Hash]
			if !ok {
				return false, nil
			}
			d.State, d.UserID = DeviceDenied, by.UserID
			if approve {
				d.State, m.approved[k] = DeviceApproved, s
			}
			m.devices[k] = d
			return true, nil
		}
	}
	return false, nil
}

func (m *memSessions) PollDevice(_ context.Context, deviceHash [32]byte, now time.Time, s Session) (Poll, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return Poll{}, m.err
	}
	d, ok := m.devices[deviceHash]
	if !ok || !d.Expires.After(now) {
		return Poll{}, nil
	}
	out := Poll{State: d.State, UserID: d.UserID}
	switch d.State {
	case DevicePending:
		return out, nil
	case DeviceApproved:
		by := m.approved[deviceHash]
		s.UserID, s.Kind, s.Label, s.Client, s.Began, s.Sub, s.SID = d.UserID, KindCLI, d.Label, d.Client, by.began(), by.Sub, by.SID
		m.store(s)
	}
	delete(m.devices, deviceHash)
	return out, nil
}

func (m *memSessions) row(hash [32]byte) (Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.rows[hash]
	return s, ok
}

func (m *memSessions) deviceCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.devices)
}

func (m *memSessions) Lookup(_ context.Context, hash [32]byte, kind Kind, now time.Time) (Session, bool, error) {
	m.mu.Lock()
	m.lookups++
	s, ok := m.rows[hash]
	err, hook := m.err, m.inLookup
	m.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return Session{}, false, err
	}
	if !ok || s.Kind != kind || !s.Expires.After(now) {
		return Session{}, false, nil
	}
	return s, true, nil
}

func (m *memSessions) Extend(_ context.Context, hash [32]byte, expires, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return false, m.err
	}
	m.extends++
	s, ok := m.rows[hash]
	if !ok || s.Kind != KindSite || !s.Expires.After(now) {
		return false, nil
	}
	s.Expires = expires
	m.rows[hash] = s
	return true, nil
}

func (m *memSessions) Delete(_ context.Context, hash [32]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	delete(m.rows, hash)
	return nil
}

func (m *memSessions) DeleteUser(_ context.Context, userID int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return 0, m.err
	}
	var n int64
	for h, s := range m.rows {
		if s.UserID == userID {
			delete(m.rows, h)
			m.putOut[h] = s.Kind == KindSite
			n++
		}
	}
	for h, d := range m.devices {
		if d.UserID == userID {
			delete(m.devices, h)
		}
	}
	return n, nil
}

func (m *memSessions) PutOut(_ context.Context, hash [32]byte) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.putOut[hash], m.err
}

func (m *memSessions) DeleteExpired(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for h, s := range m.rows {
		if s.Expires.Before(before) {
			delete(m.rows, h)
			n++
		}
	}
	return n, nil
}

func (m *memSessions) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

func (m *memSessions) lookupCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lookups
}

// memPeople records who was touched and the cards of their sign-ins.
type memPeople struct {
	mu      sync.Mutex
	touched []tg.User
	cards   map[int64][2]string // name, photo
	err     error
	cardErr error
}

func (p *memPeople) SetCard(_ context.Context, userID int64, name, photoURL string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cardErr != nil {
		return p.cardErr
	}
	if p.cards == nil {
		p.cards = map[int64][2]string{}
	}
	p.cards[userID] = [2]string{name, photoURL}
	return nil
}

func (p *memPeople) SetName(_ context.Context, userID int64, name string) error {
	p.mu.Lock()
	photo := p.cards[userID][1]
	p.mu.Unlock()
	return p.SetCard(context.Background(), userID, name, photo)
}

func (p *memPeople) card(userID int64) [2]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cards[userID]
}

func (p *memPeople) Touch(_ context.Context, u tg.User, chat *tg.Chat) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if chat != nil {
		panic("sign-in touches a person, never a chat")
	}
	if p.err != nil {
		return p.err
	}
	p.touched = append(p.touched, u)
	return nil
}

func (p *memPeople) users() []tg.User {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]tg.User(nil), p.touched...)
}

// harness is the whole thing on one page: the public server with the sign-in
// routes mounted as main.go mounts them, a fake Telegram, and a browser.
type harness struct {
	t     *testing.T
	clock *testClock
	idp   *fakeIDP
	// account is the made-up Asterfield account, nil without withAccount.
	account  *fakeIDP
	auth     *Auth
	srv      *web.Server
	sessions Sessions
	people   People
	logs     *bytes.Buffer
}

type harnessOpts struct {
	sessions Sessions
	people   People
	noClient bool
	// withAccount configures the Asterfield account.
	withAccount bool
	limits      web.Limits
	// withLimits keeps the real rate limits; otherwise the auth class is
	// unlimited, since a test makes many sign-ins from one address.
	withLimits bool
	// proxies are the trusted proxies; a test request comes from
	// 192.0.2.1.
	proxies []netip.Prefix
}

func newHarness(t *testing.T, opts ...func(*harnessOpts)) *harness {
	t.Helper()
	o := harnessOpts{}
	for _, f := range opts {
		f(&o)
	}
	if o.sessions == nil {
		o.sessions = newMemSessions()
	}
	if o.people == nil {
		o.people = &memPeople{}
	}
	clock := newTestClock()
	h := &harness{t: t, clock: clock, sessions: o.sessions, people: o.people, logs: &bytes.Buffer{}}
	h.idp = newFakeIDP(t, clock)
	cfg := Config{
		BotToken: testBotToken,
		Issuer:   h.idp.URL,
		Sessions: o.sessions,
		People:   o.people,
		Log:      slog.New(slog.NewTextHandler(&syncWriter{w: h.logs}, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:      clock.Now,
	}
	if !o.noClient {
		cfg.ClientID, cfg.ClientSecret, cfg.SiteURL = testClientID, testClientSecret, testSiteURL
	}
	if o.withAccount {
		h.account = newFakeAccount(t, clock)
		cfg.Asterfield = config.Asterfield{Issuer: h.account.URL, ClientID: accountClientID, ClientSecret: accountClientSecret}
		cfg.Accounts = o.sessions.(Accounts)
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.auth = a
	wcfg := web.Config{Person: a.PersonKey, R2Endpoint: "https://abc123.r2.cloudflarestorage.com", TrustedProxies: o.proxies, Refuse: Gate, Now: clock.Now}
	if !o.withLimits {
		// Polling keeps its real limit: it is how slow_down is made.
		wcfg.Limits = web.Limits{web.ClassAuth: web.ClassLimit{}, web.ClassSilent: web.ClassLimit{}, web.ClassDeviceStart: web.ClassLimit{}, web.ClassDevice: web.ClassLimit{}}
	}
	if o.limits != nil {
		wcfg.Limits = o.limits
	}
	srv, err := web.New(wcfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Mount(srv)
	// What other code does with the contract. The API's /api/me renews the
	// session as this one does.
	srv.Handle("GET /api/me", a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.Person(r)
		if !ok {
			t.Error("Person said nobody inside Require")
		}
		a.Renew(w, r)
		writeJSON(w, http.StatusOK, map[string]int64{"id": id})
	})))
	// A route of the agent API, which a CLI's token reaches.
	srv.Handle("GET /api/agent/v1/status", a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := a.Person(r)
		writeJSON(w, http.StatusOK, map[string]int64{"id": id})
	})))
	srv.Handle("GET /api/open", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.Person(r)
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "ok": ok})
	}))
	h.srv = srv
	return h
}

func withSessions(s Sessions) func(*harnessOpts) { return func(o *harnessOpts) { o.sessions = s } }
func withPeople(p People) func(*harnessOpts)     { return func(o *harnessOpts) { o.people = p } }
func withoutClient() func(*harnessOpts)          { return func(o *harnessOpts) { o.noClient = true } }
func withAccount() func(*harnessOpts)            { return func(o *harnessOpts) { o.withAccount = true } }
func withRealLimits() func(*harnessOpts)         { return func(o *harnessOpts) { o.withLimits = true } }
func withTrustedProxy() func(*harnessOpts) {
	return func(o *harnessOpts) { o.proxies = []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")} }
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func (h *harness) logText() string { return h.logs.String() }

// resp is one answer, read in full.
type resp struct {
	code   int
	header http.Header
	body   string
}

func (r resp) location() string { return r.header.Get("Location") }

// cookie returns the Set-Cookie of the name, or nil.
func (r resp) cookie(name string) *http.Cookie {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// rawSetCookie is the Set-Cookie line of the name, as sent.
func (r resp) rawSetCookie(name string) string {
	for _, line := range r.header.Values("Set-Cookie") {
		if strings.HasPrefix(line, name+"=") {
			return line
		}
	}
	return ""
}

// browser keeps cookies and talks to the site directly and to the provider
// over HTTP. Redirects are followed by hand so a test sees every step.
type browser struct {
	h       *harness
	cookies map[string]string
	bearer  string
	// ua is the User-Agent the browser sends, when set.
	ua string
}

func (h *harness) browser() *browser { return &browser{h: h, cookies: map[string]string{}} }

// do sends a request to the site or to the provider. url may be absolute, or a
// path on the site. A POST says it comes from the site itself, as a browser's
// fetch does.
func (b *browser) do(method, target string, body string, headers ...string) resp {
	b.h.t.Helper()
	if strings.HasPrefix(target, "/") {
		target = testSiteURL + target
	}
	if strings.HasPrefix(target, b.h.idp.URL) || (b.h.account != nil && strings.HasPrefix(target, b.h.account.URL)) {
		req, err := http.NewRequest(method, target, strings.NewReader(body))
		if err != nil {
			b.h.t.Fatal(err)
		}
		c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := c.Do(req)
		if err != nil {
			b.h.t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return resp{code: res.StatusCode, header: res.Header, body: string(raw)}
	}
	if !strings.HasPrefix(target, testSiteURL) {
		b.h.t.Fatalf("the browser was sent to %q, which is neither the site nor the provider", target)
	}
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if method == http.MethodPost {
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
	}
	for name, v := range b.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: v})
	}
	if b.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+b.bearer)
	}
	if b.ua != "" {
		req.Header.Set("User-Agent", b.ua)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	b.h.srv.ServeHTTP(rec, req)
	res := rec.Result()
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return resp{code: res.StatusCode, header: res.Header, body: rec.Body.String()}
}

func (b *browser) get(target string) resp { return b.do(http.MethodGet, target, "") }

// provider is where Sign in leads: the account when it is configured.
func (h *harness) provider() *fakeIDP {
	if h.account != nil {
		return h.account
	}
	return h.idp
}

// startLogin opens /auth/login and returns the provider's URL it sent the
// browser to.
func (b *browser) startLogin(returnTo string) string {
	b.h.t.Helper()
	target := "/auth/login"
	if returnTo != "" {
		target += "?return_to=" + url.QueryEscape(returnTo)
	}
	r := b.get(target)
	if r.code != http.StatusSeeOther || !strings.HasPrefix(r.location(), b.h.provider().URL+"/auth?") {
		b.h.t.Fatalf("login: status %d, Location %q, body %q", r.code, r.location(), r.body)
	}
	return r.location()
}

// approve is the person pressing Confirm at Telegram: it follows the
// authorization URL and returns the callback URL it redirects to.
func (b *browser) approve(authURL string) string {
	b.h.t.Helper()
	r := b.get(authURL)
	if r.code != http.StatusFound {
		b.h.t.Fatalf("authorize: status %d, body %q", r.code, r.body)
	}
	return r.location()
}

// signIn does the whole round trip and returns the callback's answer.
func (b *browser) signIn(returnTo string) resp {
	b.h.t.Helper()
	return b.get(b.approve(b.startLogin(returnTo)))
}

// me asks /api/me, which sits behind Require.
func (b *browser) me() resp { return b.get("/api/me") }

// status asks a route of the agent API, which sits behind Require and
// takes a CLI's token.
func (b *browser) status() resp { return b.get("/api/agent/v1/status") }

// signedIn reports who the site thinks this browser is.
func (b *browser) signedIn() (int64, bool) {
	b.h.t.Helper()
	r := b.get("/api/open")
	var out struct {
		ID int64 `json:"id"`
		OK bool  `json:"ok"`
	}
	mustJSON(b.h.t, r.body, &out)
	return out.ID, out.OK
}
