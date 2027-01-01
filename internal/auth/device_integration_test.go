// SPDX-License-Identifier: Apache-2.0
//go:build integration

package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

func touch(t *testing.T, store interface {
	Touch(context.Context, tg.User, *tg.Chat) error
}, ids ...int64) {
	t.Helper()
	for _, id := range ids {
		if err := store.Touch(context.Background(), tg.User{ID: id, FirstName: "P"}, nil); err != nil {
			t.Fatal(err)
		}
	}
}

// The whole flow on the real tables: what they hold is hashes, the session
// made is a cli one with the device's words, and the code is gone once it
// gave its token.
func TestPGDeviceSignIn(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	h := newHarness(t, withSessions(NewPGSessions(store.Pool(), "")), withPeople(store), withTrustedProxy())
	touch(t, store, pgAnn)
	h.idp.userID = pgAnn
	person := h.browser()
	person.signIn("")
	agent := h.cli()
	code := agent.start("framy-cli/0.1.0", "Claude Code on build-box", "CF-IPCountry", "DE")
	agent.wantPoll(code.DeviceCode, agentapi.ErrAuthorizationPending)

	plain, _ := normalUserCode(code.UserCode)
	var row string
	if err := store.Pool().QueryRow(ctx, `SELECT to_jsonb(d)::text FROM framy.device_login d`).Scan(&row); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{code.DeviceCode, code.UserCode, plain, hex.EncodeToString([]byte(code.DeviceCode))} {
		if strings.Contains(row, secret) {
			t.Errorf("the row holds a code: %s", row)
		}
	}
	// The codes are kept keyed: a plain SHA-256 of the user code, which
	// trying 20^8 codes undoes, is not in the row.
	userSum, plainSum := h.auth.codeHash(userCodeKind, plain), sha256.Sum256([]byte(plain))
	if !strings.Contains(row, hex.EncodeToString(userSum[:])) || !strings.Contains(row, `"country": "DE"`) {
		t.Errorf("the row lacks the user code's HMAC or the country: %s", row)
	}
	if strings.Contains(row, hex.EncodeToString(plainSum[:])) {
		t.Errorf("the row holds the user code's plain SHA-256: %s", row)
	}

	var link agentapi.DeviceRequest
	mustJSON(t, person.get("/api/device/"+code.UserCode).body, &link)
	if link.Country != "DE" || link.Label != "Claude Code on build-box" {
		t.Errorf("link %+v", link)
	}
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d %s", r.code, r.body)
	}
	h.clock.Advance(5 * time.Second)
	tok := agent.wantPoll(code.DeviceCode, "")
	agent.b.bearer = tok.Token
	if r := agent.b.status(); r.code != http.StatusOK {
		t.Fatalf("the agent API with the token: %d", r.code)
	}

	var kind, label, client, id, sessionRow string
	var lastUsed *time.Time
	tokenSum := sha256.Sum256([]byte(tok.Token))
	if err := store.Pool().QueryRow(ctx,
		`SELECT kind, label, client, public_id::text, last_used_at, to_jsonb(s)::text FROM framy.session s WHERE token_hash = $1`, tokenSum[:]).
		Scan(&kind, &label, &client, &id, &lastUsed, &sessionRow); err != nil {
		t.Fatal(err)
	}
	if kind != "cli" || label != "Claude Code on build-box" || client != "framy-cli/0.1.0" || !publicID.MatchString(id) || lastUsed == nil {
		t.Errorf("session %s %q %q %s %v", kind, label, client, id, lastUsed)
	}
	if strings.Contains(sessionRow, tok.Token) || strings.Contains(sessionRow, strings.TrimPrefix(tok.Token, "fy_")) {
		t.Errorf("the session row holds the token: %s", sessionRow)
	}
	var left int
	if err := store.Pool().QueryRow(ctx, `SELECT count(*) FROM framy.device_login`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d device sign-ins left after the token, %v", left, err)
	}
	agent.wantPoll(code.DeviceCode, agentapi.ErrExpiredToken)
}

// Polls of one approved code at once make one session between them.
// bySite makes a site session of the person, which answers device codes.
func bySite(t *testing.T, sessions *PGSessions, userID int64, now time.Time) Session {
	t.Helper()
	s := Session{
		Hash: sha256.Sum256(fmt.Appendf(nil, "site of %d", userID)), UserID: userID, Kind: KindSite,
		Created: now, Expires: now.Add(SessionLife),
	}
	if err := sessions.Create(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPGADeviceCodeGivesOneToken(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sessions := NewPGSessions(store.Pool(), "")
	touch(t, store, pgAnn, pgBob)
	now := time.Now().Truncate(time.Second)
	d := DeviceLogin{
		DeviceHash: sha256.Sum256([]byte("device")), UserHash: sha256.Sum256([]byte("USERCODE")),
		Client: "framy-cli/0.1.0", Label: "laptop", Created: now, Expires: now.Add(deviceLife),
	}
	if err := sessions.StartDevice(ctx, d); err != nil {
		t.Fatal(err)
	}
	if ok, err := sessions.AnswerDevice(ctx, d.UserHash, Session{UserID: pgAnn}, true, now); err != nil || ok {
		t.Fatalf("a session that ended answers: %v, %v", ok, err)
	}
	if ok, err := sessions.AnswerDevice(ctx, d.UserHash, bySite(t, sessions, pgAnn, now), true, now); err != nil || !ok {
		t.Fatalf("AnswerDevice = %v, %v", ok, err)
	}
	if ok, _ := sessions.AnswerDevice(ctx, d.UserHash, bySite(t, sessions, pgBob, now), true, now); ok {
		t.Error("an answered sign-in was answered again")
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	tokens := 0
	for i := range 8 {
		wg.Go(func() {
			s := Session{Hash: sha256.Sum256([]byte{byte(i)}), Created: now, Expires: now.Add(CLISessionLife)}
			p, err := sessions.PollDevice(ctx, d.DeviceHash, now, s)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			switch p.State {
			case DeviceApproved:
				tokens++
				if p.UserID != pgAnn {
					t.Errorf("the token is %d's", p.UserID)
				}
			case "":
			default:
				t.Errorf("poll %+v", p)
			}
		})
	}
	wg.Wait()
	var n int
	if err := store.Pool().QueryRow(ctx, `SELECT count(*) FROM framy.session WHERE kind = 'cli' AND label = 'laptop'`).Scan(&n); err != nil || tokens != 1 || n != 1 {
		t.Errorf("%d tokens, %d sessions, %v", tokens, n, err)
	}
}

// The store's side of polling, expiry, a code another sign-in holds, and
// the stacks.
func TestPGDeviceStore(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	prod, test := NewPGSessions(store.Pool(), ""), NewPGSessions(store.Pool(), "test")
	touch(t, store, pgAnn)
	now := time.Now().Truncate(time.Second)
	d := DeviceLogin{DeviceHash: sha256.Sum256([]byte("d1")), UserHash: sha256.Sum256([]byte("U1")), Created: now, Expires: now.Add(deviceLife)}
	if err := test.StartDevice(ctx, d); err != nil {
		t.Fatal(err)
	}
	clash := d
	clash.DeviceHash = sha256.Sum256([]byte("d2"))
	if err := prod.StartDevice(ctx, clash); !errors.Is(err, ErrUserCodeTaken) {
		t.Errorf("a taken user code: %v", err)
	}

	// Another stack neither finds, answers nor polls it.
	if _, ok, err := prod.FindDevice(ctx, d.UserHash, now); ok || err != nil {
		t.Errorf("production found the test bot's: %v, %v", ok, err)
	}
	by := bySite(t, prod, pgAnn, now)
	if ok, err := prod.AnswerDevice(ctx, d.UserHash, by, true, now); ok || err != nil {
		t.Errorf("production answered the test bot's: %v, %v", ok, err)
	}
	if p, err := prod.PollDevice(ctx, d.DeviceHash, now, Session{}); p.State != "" || err != nil {
		t.Errorf("production polled the test bot's: %+v, %v", p, err)
	}

	// A pending sign-in is pending however often it is polled, and a poll
	// of it writes nothing.
	for i := range 3 {
		if p, err := test.PollDevice(ctx, d.DeviceHash, now.Add(time.Duration(i)*time.Second), Session{}); err != nil || p.State != DevicePending {
			t.Fatalf("poll %d: %+v, %v", i, p, err)
		}
	}
	got, ok, err := test.FindDevice(ctx, d.UserHash, now)
	if err != nil || !ok || got.State != DevicePending || got.DeviceHash != d.DeviceHash || !got.Expires.Equal(d.Expires) {
		t.Errorf("FindDevice %+v, %v, %v", got, ok, err)
	}

	// Past its life nothing finds, answers or polls it, and the sweep takes
	// it a day later.
	end := d.Expires
	if _, ok, _ := test.FindDevice(ctx, d.UserHash, end); ok {
		t.Error("found at its expiry")
	}
	if ok, _ := test.AnswerDevice(ctx, d.UserHash, by, true, end); ok {
		t.Error("answered at its expiry")
	}
	if p, _ := test.PollDevice(ctx, d.DeviceHash, end, Session{}); p.State != "" {
		t.Errorf("polled at its expiry: %+v", p)
	}
	if n, err := prod.DeleteExpired(ctx, end.Add(-time.Second)); err != nil || n != 0 {
		t.Errorf("DeleteExpired before = %d, %v", n, err)
	}

	// The next start on a stack takes that stack's expired sign-ins with it,
	// and leaves another stack's and the ones still alive.
	ofProd := DeviceLogin{DeviceHash: sha256.Sum256([]byte("p1")), UserHash: sha256.Sum256([]byte("P1")), Created: now, Expires: now.Add(deviceLife)}
	alive := DeviceLogin{DeviceHash: sha256.Sum256([]byte("t2")), UserHash: sha256.Sum256([]byte("T2")), Created: now.Add(time.Minute), Expires: end.Add(time.Minute)}
	for _, x := range []struct {
		p *PGSessions
		d DeviceLogin
	}{{prod, ofProd}, {test, alive}} {
		if err := x.p.StartDevice(ctx, x.d); err != nil {
			t.Fatal(err)
		}
	}
	next := DeviceLogin{DeviceHash: sha256.Sum256([]byte("t3")), UserHash: sha256.Sum256([]byte("T3")), Created: end, Expires: end.Add(deviceLife)}
	if err := test.StartDevice(ctx, next); err != nil {
		t.Fatal(err)
	}
	rows := map[string]int{}
	r, err := store.Pool().Query(ctx, `SELECT stack, count(*) FROM framy.device_login GROUP BY stack`)
	if err != nil {
		t.Fatal(err)
	}
	for r.Next() {
		var stack string
		var n int
		if err := r.Scan(&stack, &n); err != nil {
			t.Fatal(err)
		}
		rows[stack] = n
	}
	if r.Err() != nil || rows[""] != 1 || rows["test"] != 2 {
		t.Errorf("rows by stack after the next start: %v, %v", rows, r.Err())
	}
	if _, ok, _ := test.FindDevice(ctx, alive.UserHash, end); !ok {
		t.Error("a start took a sign-in still alive")
	}
	// The sweep, a day later, takes what no start came for.
	if n, err := prod.DeleteExpired(ctx, end.Add(deviceLife+time.Minute)); err != nil || n != 3 {
		t.Errorf("DeleteExpired after = %d, %v", n, err)
	}
}

// Sign out everywhere and a person's deletion take an approval nobody has
// collected, and leave a sign-in still waiting.
func TestPGApprovalsGoWithThePerson(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	sessions := NewPGSessions(store.Pool(), "")
	touch(t, store, pgAnn, pgBob)
	now := time.Now().Truncate(time.Second)
	mk := func(name string) DeviceLogin {
		d := DeviceLogin{DeviceHash: sha256.Sum256([]byte(name)), UserHash: sha256.Sum256([]byte("u" + name)), Created: now, Expires: now.Add(deviceLife)}
		if err := sessions.StartDevice(ctx, d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	annApproved, waiting, bobApproved := mk("a"), mk("w"), mk("b")
	for _, c := range []struct {
		d    DeviceLogin
		user int64
	}{{annApproved, pgAnn}, {bobApproved, pgBob}} {
		if ok, err := sessions.AnswerDevice(ctx, c.d.UserHash, bySite(t, sessions, c.user, now), true, now); !ok || err != nil {
			t.Fatalf("approve: %v, %v", ok, err)
		}
	}
	if _, err := sessions.DeleteUser(ctx, pgAnn); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := sessions.FindDevice(ctx, annApproved.UserHash, now); ok {
		t.Error("Ann's approval outlived sign out everywhere")
	}
	if _, ok, _ := sessions.FindDevice(ctx, waiting.UserHash, now); !ok {
		t.Error("a sign-in nobody answered went with Ann")
	}
	for _, stmt := range []string{
		`DELETE FROM core.presence WHERE telegram_user_id = $1`,
		`DELETE FROM core.person WHERE telegram_user_id = $1`,
	} {
		if _, err := store.Pool().Exec(ctx, stmt, pgBob); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := sessions.FindDevice(ctx, bobApproved.UserHash, now); ok {
		t.Error("Bob's approval outlived Bob")
	}
}

// The settings' list and the end of one session, on the real table.
func TestPGSessionsListAndEndOne(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	prod, test := NewPGSessions(store.Pool(), ""), NewPGSessions(store.Pool(), "test")
	touch(t, store, pgAnn, pgBob)
	now := time.Now().Truncate(time.Second)
	mk := func(p *PGSessions, secret string, user int64, kind Kind, expires time.Time) Session {
		s := Session{Hash: sha256.Sum256([]byte(secret)), UserID: user, Kind: kind, Label: secret, Client: "c", Created: now, Expires: expires}
		if err := p.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		// The database draws the public id.
		if err := store.Pool().QueryRow(ctx, `SELECT public_id::text FROM framy.session WHERE token_hash = $1`, s.Hash[:]).Scan(&s.ID); err != nil {
			t.Fatal(err)
		}
		return s
	}
	site := mk(prod, "site", pgAnn, KindSite, now.Add(time.Hour))
	cli := mk(prod, "cli", pgAnn, KindCLI, now.Add(CLISessionLife))
	mk(prod, "ended", pgAnn, KindSite, now.Add(-time.Minute))
	ofTest := mk(test, "of test", pgAnn, KindSite, now.Add(time.Hour))
	ofBob := mk(prod, "bob", pgBob, KindSite, now.Add(time.Hour))

	// The last used comes first; never used goes by when it was made.
	if ok, err := prod.Used(ctx, cli.Hash, now.Add(time.Minute), time.Time{}); !ok || err != nil {
		t.Fatalf("Used = %v, %v", ok, err)
	}
	list, err := prod.List(ctx, pgAnn, now)
	if err != nil || len(list) != 2 || list[0].Hash != cli.Hash || list[1].Hash != site.Hash {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if got := list[0]; got.ID != cli.ID || got.Kind != KindCLI || got.Label != "cli" || got.Client != "c" ||
		!got.LastUsed.Equal(now.Add(time.Minute)) || !got.Expires.Equal(cli.Expires) {
		t.Errorf("the CLI's line %+v", got)
	}
	if !list[1].LastUsed.IsZero() {
		t.Errorf("never used, yet %v", list[1].LastUsed)
	}

	// Used moves a CLI's end only forward, and not that of one that ended.
	if ok, _ := prod.Used(ctx, cli.Hash, now, now.Add(time.Hour)); !ok {
		t.Error("Used found nothing")
	}
	if s, _, _ := prod.Lookup(ctx, cli.Hash, KindCLI, now); !s.Expires.Equal(cli.Expires) {
		t.Errorf("Used moved the end back to %v", s.Expires)
	}
	if ok, _ := prod.Used(ctx, sha256.Sum256([]byte("ended")), now, now.Add(time.Hour)); ok {
		t.Error("Used raised an ended session")
	}

	// One's own only, and on its own stack.
	for name, c := range map[string]struct {
		p    *PGSessions
		user int64
		id   string
	}{
		"Ann's by Bob":                   {prod, pgBob, cli.ID},
		"the test bot's from production": {prod, pgAnn, ofTest.ID},
		"Bob's by Ann":                   {prod, pgAnn, ofBob.ID},
		"an id nobody has":               {prod, pgAnn, "00000000-0000-4000-8000-000000000001"},
	} {
		if _, found, err := c.p.DeleteID(ctx, c.user, c.id); found || err != nil {
			t.Errorf("%s: %v, %v", name, found, err)
		}
	}
	hash, found, err := prod.DeleteID(ctx, pgAnn, cli.ID)
	if err != nil || !found || hash != cli.Hash {
		t.Fatalf("DeleteID = %x, %v, %v", hash, found, err)
	}
	if _, ok, _ := prod.Lookup(ctx, cli.Hash, KindCLI, now); ok {
		t.Error("the ended session is found")
	}
	if _, ok, _ := prod.Lookup(ctx, site.Hash, KindSite, now); !ok {
		t.Error("ending one ended another")
	}
}

// A session another process ended is refused here at once: the notice of
// framy_sessions empties this process's cache, so the 30 s it would trust
// what it found do not apply.
func TestPGEndingOneSessionReachesOtherProcesses(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	touch(t, store, pgAnn)
	one := newHarness(t, withSessions(NewPGSessions(store.Pool(), "")), withPeople(store))
	two := newHarness(t, withSessions(NewPGSessions(store.Pool(), "")), withPeople(store))
	one.idp.userID = pgAnn
	person := one.browser()
	person.signIn("")
	agent := one.cli()
	tok := agent.login(person, "laptop")
	cli := byKind(person.sessions(), KindCLI)

	// The other process listens as internal/api's listener does.
	conn, err := store.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN "+SessionsChannel); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(context.Background(), "UNLISTEN *")

	elsewhere := &browser{h: two, cookies: map[string]string{}, bearer: tok.Token}
	if r := elsewhere.status(); r.code != http.StatusOK {
		t.Fatalf("the other process: %d", r.code)
	}
	if r := person.do(http.MethodDelete, "/api/sessions/"+cli.ID, ""); r.code != http.StatusNoContent {
		t.Fatalf("end: %d", r.code)
	}
	// Without the notice the other process still trusts its cache.
	if r := elsewhere.status(); r.code != http.StatusOK {
		t.Fatalf("the cache of the other process was not used: %d", r.code)
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	n, err := conn.Conn().WaitForNotification(wait)
	if err != nil || n.Channel != SessionsChannel || n.Payload != "" {
		t.Fatalf("notice %+v, %v", n, err)
	}
	two.auth.ForgetAll()
	if r := elsewhere.status(); r.code != http.StatusUnauthorized {
		t.Errorf("the other process after the notice: %d", r.code)
	}
}

// Rows made before migration 037, or by a binary that does not know it, get
// a public id of their own, and the kinds stay the three.
func TestPGSessionColumnsOfMigration037(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	touch(t, store, pgAnn)
	pool := store.Pool()
	for _, secret := range []string{"old one", "old two"} {
		sum := sha256.Sum256([]byte(secret))
		if _, err := pool.Exec(ctx, `INSERT INTO framy.session (token_hash, user_id, kind, expires_at) VALUES ($1, $2, 'site', now() + interval '1 hour')`, sum[:], pgAnn); err != nil {
			t.Fatal(err)
		}
	}
	var ids, distinct int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT public_id) FROM framy.session WHERE public_id IS NOT NULL AND label = '' AND client = ''`).Scan(&ids, &distinct); err != nil || ids != 2 || distinct != 2 {
		t.Errorf("%d rows with a public id, %d distinct, %v", ids, distinct, err)
	}
	sum := sha256.Sum256([]byte("other"))
	if _, err := pool.Exec(ctx, `INSERT INTO framy.session (token_hash, user_id, kind, expires_at) VALUES ($1, $2, 'robot', now())`, sum[:], pgAnn); err == nil {
		t.Error("a kind of no use was stored")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO framy.session (token_hash, user_id, kind, expires_at, label) VALUES ($1, $2, 'cli', now(), $3)`, sum[:], pgAnn, strings.Repeat("x", 65)); err == nil {
		t.Error("a label over 64 characters was stored")
	}
}
