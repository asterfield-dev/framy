// SPDX-License-Identifier: Apache-2.0
//go:build integration

package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asterfield-dev/tg"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/db"
)

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM `+sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// ourAccounts are the accounts of these tests' people: another package's
// tests leave theirs in the same database.
const ourAccounts = `framy.asterfield_person WHERE user_id BETWEEN 8000 AND 8999`

// The account on the real tables: who it is is written beside the number, and
// "sign out everywhere" takes the site's session, the CLI's, an approval
// nobody collected, and what did not come of the account.
func TestPGSignInThroughTheAccount(t *testing.T) {
	store := testStore(t)
	pool := store.Pool()
	h := newHarness(t, withSessions(NewPGSessions(pool, "")), withPeople(store), withAccount())
	h.account.userID, h.account.name = pgAnn, "Ann"

	old := newHarness(t, withSessions(NewPGSessions(pool, "")), withPeople(store))
	before := old.signInAs(pgAnn)
	before.h = h

	person := h.browser()
	if r := person.signIn("/library"); r.location() != "/library" {
		t.Fatalf("callback: %q\n%s", r.location(), h.logText())
	}
	wantIn(t, person, pgAnn, "through the account")
	if n := count(t, pool, `framy.asterfield_person WHERE sub = $1::uuid AND user_id = $2`, accountSub, pgAnn); n != 1 {
		t.Errorf("%d rows of the account", n)
	}
	if c, err := store.Card(context.Background(), pgAnn); err != nil || c.Name != "Ann" {
		t.Errorf("card %+v, %v", c, err)
	}
	agent := h.cli()
	agent.login(person, "laptop")
	oldAgent := h.cli()
	oldAgent.login(before, "old laptop")
	waiting := h.cli()
	code := waiting.start("framy-cli/0.1.0", "server")
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d", r.code)
	}
	if n := count(t, pool, `framy.asterfield_session WHERE sub = $1::uuid`, accountSub); n != 2 {
		t.Errorf("%d sessions of the account, want the site's and the CLI's", n)
	}

	e := h.account.event(accountSub, eventLogout, nil)
	h.told(e)
	wantOut(t, person, "the site")
	if r := agent.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("the CLI: %d", r.code)
	}
	waiting.wantPoll(code.DeviceCode, "expired_token")
	wantOut(t, before, "a session from before the account")
	if r := oldAgent.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("a CLI from before the account: %d", r.code)
	}

	// The same token again after a new sign-in changes nothing.
	h.clock.Advance(time.Second)
	person.signIn("")
	h.told(e)
	wantIn(t, person, pgAnn, "after the event again")

	// Another main Telegram.
	h.account.userID = pgBob
	b := h.browser()
	if r := b.signIn("/"); r.location() != "/?sign_in=other" {
		t.Fatalf("another main Telegram: %q\n%s", r.location(), h.logText())
	}
	wantIn(t, b, pgBob, "the new main Telegram")
	wantOut(t, person, "the old one")
	h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": pgAnn, "telegram_ids": []int64{pgAnn, pgBob}}))
	wantOut(t, b, "after the main Telegram went back")
	var ids []int64
	if err := pool.QueryRow(context.Background(), `SELECT telegram_ids FROM framy.asterfield_person WHERE sub = $1::uuid`, accountSub).Scan(&ids); err != nil || len(ids) != 2 {
		t.Errorf("the Telegrams of the account: %v, %v", ids, err)
	}

	h.told(h.account.event(accountSub, eventDeleted, nil))
	if n := count(t, pool, `framy.asterfield_person WHERE sub = $1::uuid`, accountSub); n != 0 {
		t.Errorf("a deleted account is still known")
	}
}

func TestPGAccountsMerge(t *testing.T) {
	store := testStore(t)
	pool := store.Pool()
	h := newHarness(t, withSessions(NewPGSessions(pool, "")), withPeople(store), withAccount())
	ann, bob := h.browser(), h.browser()
	h.account.userID = pgAnn
	ann.signIn("")
	h.account.sub, h.account.userID = otherSub, pgBob
	bob.signIn("")
	waiting := h.cli()
	code := waiting.start("framy-cli/0.1.0", "server")
	if r := bob.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d", r.code)
	}
	h.told(h.account.event(accountSub, eventMerged, map[string]any{"from": otherSub, "telegram_id": pgAnn, "telegram_ids": []int64{pgAnn, pgBob}}))
	wantIn(t, ann, pgAnn, "the account that stays")
	wantIn(t, bob, pgBob, "the account that was joined")
	waiting.b.bearer = waiting.wantPoll(code.DeviceCode, "").Token
	if n := count(t, pool, `framy.asterfield_session WHERE sub = $1::uuid`, accountSub); n != 3 {
		t.Errorf("%d sessions of the account after the merge, want 3", n)
	}
	if n := count(t, pool, ourAccounts); n != 1 {
		t.Errorf("%d accounts after the merge", n)
	}
	h.account.sub, h.account.userID = accountSub, pgAnn
	if r := h.browser().signIn("/"); r.location() != "/?sign_in=other" {
		t.Errorf("the first sign-in after: %q", r.location())
	}
	wantIn(t, ann, pgAnn, "the main Telegram's session")
	wantOut(t, bob, "the other Telegram's session")
	if r := waiting.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("the other Telegram's CLI: %d", r.code)
	}

	// A merge with an account framy never saw keeps what it knows.
	h.told(h.account.event(accountSub, eventMerged, map[string]any{"from": "00000000-0000-4000-8000-000000000001"}))
	if n := count(t, pool, `framy.asterfield_person WHERE sub = $1::uuid AND user_id = $2`, accountSub, pgAnn); n != 1 {
		t.Error("a merge with an unknown account lost the known one")
	}
}

// "Sign out everywhere" at the moment a session of the account approves a
// CLI, the CLI collects its token, and two more sign-ins from before it are
// written, one of the account and one of the Mini App: whichever is first, no
// session of the person is left.
func TestPGNothingSlipsPastSignOutEverywhere(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	pool := store.Pool()
	sessions := NewPGSessions(pool, "")
	touch(t, store, pgAnn)
	start := time.Now().Truncate(time.Second)
	issued := 0
	var refused atomic.Int32
	for i := range 60 {
		now := start.Add(time.Duration(2*i) * time.Second)
		key := func(s string) [32]byte { return sha256.Sum256([]byte{byte(i), s[0]}) }
		by := Session{Hash: key("s"), UserID: pgAnn, Sub: accountSub, Kind: KindSite, Created: now, Expires: now.Add(time.Hour)}
		in := AccountSignIn{Sub: accountSub, UserID: pgAnn, At: now}
		if _, err := sessions.SignIn(ctx, in, now); err != nil {
			t.Fatal(err)
		}
		if err := sessions.Create(ctx, by); err != nil {
			t.Fatal(err)
		}
		d := DeviceLogin{DeviceHash: key("d"), UserHash: key("u"), Created: now, Expires: now.Add(deviceLife)}
		if err := sessions.StartDevice(ctx, d); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := sessions.AnswerDevice(ctx, d.UserHash, by, true, now); err != nil {
				t.Error("approve:", err)
			}
		})
		wg.Go(func() {
			for range 6 {
				p, err := sessions.PollDevice(ctx, d.DeviceHash, now, Session{Hash: key("c"), Created: now, Expires: now.Add(CLISessionLife)})
				if err != nil {
					t.Error("poll:", err)
				}
				if p.State == DeviceApproved {
					issued++
				}
				if p.State != DevicePending {
					return
				}
			}
		})
		for name, sub := range map[string]string{"n": accountSub, "m": ""} {
			wg.Go(func() {
				time.Sleep(time.Duration(i%7) * 300 * time.Microsecond)
				s := Session{Hash: key(name), UserID: pgAnn, Sub: sub, Kind: KindSite, Began: now, Created: now.Add(time.Second), Expires: now.Add(time.Hour)}
				if err := sessions.Create(ctx, s); errors.Is(err, ErrSignedOut) {
					refused.Add(1)
				} else if err != nil {
					t.Error("sign in:", err)
				}
			})
		}
		wg.Go(func() {
			time.Sleep(time.Duration(i%12) * 200 * time.Microsecond)
			if _, err := sessions.Apply(ctx, AccountEvent{Kind: EventLogout, ID: randHex(), Sub: accountSub, At: now}, now); err != nil {
				t.Error("sign out everywhere:", err)
			}
		})
		wg.Wait()
		if _, err := sessions.PollDevice(ctx, d.DeviceHash, now, Session{Hash: key("c"), Created: now, Expires: now.Add(CLISessionLife)}); err != nil {
			t.Fatal(err)
		}
		if n := count(t, pool, `framy.session WHERE user_id = $1`, pgAnn); n != 0 {
			t.Fatalf("round %d: %d sessions outlived sign out everywhere", i, n)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM framy.device_login`); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("the CLI got its token before the sign-out in %d of 60 rounds, and %d of 120 sign-ins came after it", issued, refused.Load())
}

// One event sent several times at once is done once, its id goes after
// eight days, and everything of a person goes with the person.
func TestPGAccountEventsAndTheirIDs(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	pool := store.Pool()
	sessions := NewPGSessions(pool, "")
	touch(t, store, pgAnn)
	now := time.Now().Truncate(time.Second)
	mk := func(name string) {
		s := Session{Hash: sha256.Sum256([]byte(name)), UserID: pgAnn, Sub: accountSub, Kind: KindSite, Created: now, Expires: now.Add(time.Hour)}
		if err := sessions.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	mk("one")
	mk("two")
	e := AccountEvent{Kind: EventLogout, ID: "the-id", Sub: accountSub, At: now}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var ended int64
	for range 6 {
		wg.Go(func() {
			n, err := sessions.Apply(ctx, e, now)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
			}
			ended += n
		})
	}
	wg.Wait()
	if ended != 2 {
		t.Errorf("%d sessions ended, want 2", ended)
	}
	seen := now
	now = now.Add(time.Second)
	mk("three")
	if n, err := sessions.Apply(ctx, e, now); n != 0 || err != nil {
		t.Errorf("the event again: %d, %v", n, err)
	}
	if _, err := sessions.DeleteExpired(ctx, seen.Add(eventLife)); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `framy.asterfield_event`); n != 1 {
		t.Errorf("%d ids after exactly eight days", n)
	}
	if _, err := sessions.DeleteExpired(ctx, seen.Add(eventLife+time.Second)); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `framy.asterfield_event`); n != 0 {
		t.Errorf("%d ids after eight days", n)
	}
	if n := count(t, pool, `framy.asterfield_out`) + count(t, pool, `framy.asterfield_out_person`); n != 0 {
		t.Errorf("%d sign-outs kept after every sign-in from before them is too old", n)
	}

	mk("four")
	if other, err := sessions.SignIn(ctx, AccountSignIn{Sub: accountSub, UserID: pgAnn, At: now}, now); other || err != nil {
		t.Fatalf("SignIn = %v, %v", other, err)
	}
	for _, stmt := range []string{
		`DELETE FROM core.presence WHERE telegram_user_id = $1`,
		`DELETE FROM core.person WHERE telegram_user_id = $1`,
	} {
		if _, err := pool.Exec(ctx, stmt, pgAnn); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, pool, ourAccounts) + count(t, pool, `framy.asterfield_session`); n != 0 {
		t.Errorf("%d rows of the account outlived the person", n)
	}
}

// The first sign-in of an account says so when another of its Telegrams has
// works or a key here, and only then.
func TestPGTheFirstSignInAsAnotherTelegram(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	pool := store.Pool()
	sessions := NewPGSessions(pool, "")
	for _, id := range []int64{pgAnn, pgBob} {
		if err := store.Touch(ctx, tg.User{ID: id, FirstName: "P"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		`INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ('test/auth', 'image', 'Auth', 'test') ON CONFLICT (id) DO NOTHING`,
		`INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, routes, fetched_at)
		 VALUES ('openrouter:test/auth', 'test/auth', 'openrouter', 'test/auth', 'Test: Auth', '[]', now()) ON CONFLICT (id) DO NOTHING`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, stmt := range []string{
			`DELETE FROM framy.job WHERE offer_id = 'openrouter:test/auth'`,
			`DELETE FROM framy.catalog_offer WHERE id = 'openrouter:test/auth'`,
			`DELETE FROM framy.catalog_model WHERE id = 'test/auth'`,
		} {
			if _, err := pool.Exec(ctx, stmt); err != nil {
				t.Error(err)
			}
		}
	})
	first := func() bool {
		t.Helper()
		if _, err := pool.Exec(ctx, `DELETE FROM framy.asterfield_person WHERE sub = $1::uuid`, accountSub); err != nil {
			t.Fatal(err)
		}
		other, err := sessions.SignIn(ctx, AccountSignIn{Sub: accountSub, UserID: pgAnn, Also: []int64{pgNew, pgBob}, At: time.Now()}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return other
	}
	if first() {
		t.Error("nobody has anything here, and another library is spoken of")
	}
	for name, stmts := range map[string][2]string{
		"a run": {
			`INSERT INTO framy.job (user_id, surface, kind, offer_id, provider, model_id, prompt, status, queued_at, finished_at)
			 VALUES ($1, 'site', 'image', 'openrouter:test/auth', 'openrouter', 'test/auth', 'a fox', 'done', now(), now())`,
			`DELETE FROM framy.job WHERE user_id = $1`},
		"a key": {
			`INSERT INTO framy.connection (id, user_id, provider, ciphertext, wrapped_dek, kek_version, last4, status)
			 VALUES (gen_random_uuid(), $1, 'openai', 'c', 'd', 1, 'WXYZ', 'valid')`,
			`DELETE FROM framy.connection WHERE user_id = $1`},
	} {
		if _, err := pool.Exec(ctx, stmts[0], pgBob); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !first() {
			t.Errorf("%s of another Telegram is not spoken of", name)
		}
		if other, err := sessions.SignIn(ctx, AccountSignIn{Sub: accountSub, UserID: pgAnn, Also: []int64{pgBob}, At: time.Now()}, time.Now()); other || err != nil {
			t.Errorf("%s: said twice, %v", name, err)
		}
		if _, err := pool.Exec(ctx, stmts[1], pgBob); err != nil {
			t.Fatal(err)
		}
	}
}

// pgOutPlace is an outPlace on the real tables.
func pgOutPlace(t *testing.T, store *db.Store) *outPlace {
	sessions := NewPGSessions(store.Pool(), "")
	return &outPlace{
		now:    newHarness(t, withSessions(sessions), withPeople(store), withAccount()),
		before: newHarness(t, withSessions(sessions), withPeople(store)),
		ann:    pgAnn, bob: pgBob,
	}
}

// Every scenario of a sign-out in the account, on the real tables.
func TestPGSigningOutInTheAccount(t *testing.T) {
	for _, s := range outScenarios {
		t.Run(s.name, func(t *testing.T) {
			s.run(t, pgOutPlace(t, testStore(t)))
		})
	}
}

// What docs/releases.md says to run by hand has to fit the tables as they are.
func TestPGStatementsOfTheReleaseNotes(t *testing.T) {
	raw, err := os.ReadFile("../../docs/releases.md")
	if err != nil {
		t.Fatal(err)
	}
	var statements []string
	for part := range strings.SplitSeq(string(raw), "```sql\n") {
		if sql, _, ok := strings.Cut(part, "```"); ok && strings.Contains(sql, "framy.asterfield_") {
			statements = append(statements, sql)
		}
	}
	if len(statements) != 2 {
		t.Fatalf("%d statements about the account, want the one of going back and the one of a stolen key", len(statements))
	}
	for i, sql := range statements {
		store := testStore(t)
		p := pgOutPlace(t, store)
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		early, other := p.old(t, p.ann), p.old(t, p.bob)
		b := h.browser()
		b.signIn("")
		agent, earlyAgent := h.cli(), h.cli()
		agent.login(b, "through the account")
		earlyAgent.login(early, "from before it")
		waiting := h.cli()
		code := waiting.start("framy-cli/0.1.0", "server")
		if r := b.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
			t.Fatalf("approve: %d", r.code)
		}
		if _, err := store.Pool().Exec(t.Context(), sql); err != nil {
			t.Fatalf("statement %d: %v", i+1, err)
		}
		// framy is not running while they are run.
		h.auth.ForgetAll()
		wantOut(t, b, "what came through the account")
		p.wantCLI(t, agent, false, "a CLI let in through the account")
		wantIn(t, other, p.bob, "somebody with no account")
		stolen := strings.Contains(sql, "asterfield_session")
		if stolen {
			wantIn(t, early, p.ann, "a session from before the account")
			waiting.wantPoll(code.DeviceCode, "expired_token")
		} else {
			wantOut(t, early, "a session from before the account")
		}
		p.wantCLI(t, earlyAgent, stolen, "a CLI from before the account")
	}
}
