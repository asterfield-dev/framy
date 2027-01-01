// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// outPlace is where the scenarios of a sign-out in the account run: over the
// sessions in memory, and over the real tables with the tag integration.
type outPlace struct {
	// now is a page with the account, before one from before it.
	now, before *harness
	ann, bob    int64
}

// as makes the account's next sign-ins ann's or bob's, in the account sub
// and its browser sid.
func (p *outPlace) as(userID int64, sub, sid string) {
	p.now.account.mu.Lock()
	defer p.now.account.mu.Unlock()
	p.now.account.userID, p.now.account.sub, p.now.account.sid = userID, sub, sid
}

// old is a browser signed in with Telegram Login before the account was on.
func (p *outPlace) old(t *testing.T, userID int64) *browser {
	t.Helper()
	p.before.idp.userID = userID
	b := p.before.browser()
	if r := b.signIn(""); r.location() != "/" {
		t.Fatalf("a sign-in before the account: %q", r.location())
	}
	b.h = p.now
	return b
}

func (p *outPlace) wantCLI(t *testing.T, c *cli, in bool, what string) {
	t.Helper()
	want := http.StatusUnauthorized
	if in {
		want = http.StatusOK
	}
	if r := c.b.status(); r.code != want {
		t.Errorf("%s: %d, want %d", what, r.code, want)
	}
}

// later moves both clocks.
func (p *outPlace) later(d time.Duration) {
	p.now.clock.Advance(d)
	p.before.clock.Advance(d)
}

const secondSID = "c2Vjb25kLWJyb3dzZXItb2YtdGhlLWFjY291bnQ"

var outScenarios = []struct {
	name string
	run  func(t *testing.T, p *outPlace)
}{
	// The reviewer's test. Somebody else got in with a way to sign in that
	// was not theirs, and its owner took it off the account: the account
	// says identities-changed, where the Telegram is the same, and
	// backchannel-logout. It said "200 days later: site IN, CLI IN".
	{"a way to sign in is taken off", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		thief := h.browser()
		thief.signIn("")
		agent := h.cli()
		agent.login(thief, "laptop")
		early := p.old(t, p.ann)
		earlyAgent := h.cli()
		earlyAgent.login(early, "old laptop")
		for range 10 {
			p.later(20 * 24 * time.Hour)
			for _, b := range []*browser{thief, early} {
				if r := b.me(); r.code != http.StatusOK {
					t.Fatalf("a session in use ended: %d", r.code)
				}
			}
			p.wantCLI(t, agent, true, "a CLI in use")
			p.wantCLI(t, earlyAgent, true, "a CLI in use from before the account")
		}
		h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": p.ann, "telegram_ids": []int64{p.ann}}))
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantOut(t, thief, "200 days later: site")
		p.wantCLI(t, agent, false, "200 days later: CLI")
		wantOut(t, early, "a site session from before the account")
		p.wantCLI(t, earlyAgent, false, "a CLI from before the account")
	}},
	{"out everywhere ends what did not come of the account", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		person := h.browser()
		person.signIn("")
		early, other := p.old(t, p.ann), p.old(t, p.bob)
		mini := h.browser()
		mini.bearer = h.mini(mini, signInitData(testBotToken, miniAppFields(h.clock.Now(), p.ann)), http.StatusOK)
		byMini := h.cli()
		byMini.login(mini, "let in by the Mini App")
		// Approved by the Mini App, and not collected yet.
		waiting := h.cli()
		code := waiting.start("framy-cli/0.1.0", "server")
		if r := mini.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
			t.Fatalf("approve: %d", r.code)
		}
		p.later(time.Minute)
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantOut(t, person, "the site")
		wantOut(t, early, "the site from before the account")
		wantOut(t, mini, "the Mini App")
		p.wantCLI(t, byMini, false, "a CLI the Mini App let in")
		waiting.wantPoll(code.DeviceCode, "expired_token")
		wantIn(t, other, p.bob, "somebody else")
	}},
	// The same launch data would sign the Mini App in again by itself, and
	// that one could let a CLI in for months.
	{"the Mini App has to be opened again", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		h.browser().signIn("")
		b := h.browser()
		launch := signInitData(testBotToken, miniAppFields(h.clock.Now(), p.ann))
		b.bearer = h.mini(b, launch, http.StatusOK)
		p.later(time.Minute)
		h.told(h.account.event(accountSub, eventLogout, nil))
		p.later(time.Second)
		if r := b.do(http.MethodPost, "/auth/miniapp", `{"init_data":`+quote(launch)+`}`); r.code != http.StatusUnauthorized || !strings.Contains(r.body, "init_data_expired") {
			t.Errorf("the launch from before the sign-out: %d %s", r.code, r.body)
		}
		b.bearer = h.mini(b, signInitData(testBotToken, miniAppFields(h.clock.Now(), p.ann)), http.StatusOK)
		wantIn(t, b, p.ann, "the Mini App opened again")
	}},
	{"a late event ends only what began by then", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		thief := h.browser()
		thief.signIn("")
		early := p.old(t, p.ann)
		p.later(time.Minute)
		e := h.account.event(accountSub, eventLogout, nil)
		p.later(time.Minute)
		// framy has not heard of it yet: the person comes back, and whoever
		// should be out lets programs in.
		person := h.browser()
		person.signIn("")
		mine := h.cli()
		mine.login(person, "mine")
		late, lateEarly := h.cli(), h.cli()
		late.login(thief, "let in after the sign-out")
		lateEarly.login(early, "let in after the sign-out, from before the account")
		e["iat"], e["exp"] = h.clock.Now().Unix(), h.clock.Now().Add(2*time.Minute).Unix()
		h.told(e)
		wantOut(t, thief, "the session from before the sign-out")
		wantOut(t, early, "the session from before the account")
		p.wantCLI(t, late, false, "a CLI it let in later")
		p.wantCLI(t, lateEarly, false, "a CLI the older one let in later")
		wantIn(t, person, p.ann, "the session from after the sign-out")
		p.wantCLI(t, mine, true, "its CLI")
	}},
	{"one session of the account", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		here := h.browser()
		here.signIn("")
		agent := h.cli()
		agent.login(here, "let in from here")
		p.as(p.ann, accountSub, secondSID)
		there := h.browser()
		there.signIn("")
		thereAgent := h.cli()
		thereAgent.login(there, "let in from there")
		early := p.old(t, p.ann)
		sid := func(c map[string]any) { c["sid"] = accountSID }
		h.told(h.account.event(otherSub, eventLogout, nil, sid))
		wantIn(t, here, p.ann, "the same name in another account")
		h.told(h.account.event(accountSub, eventLogout, nil, sid))
		wantOut(t, here, "what came of the session that ended")
		p.wantCLI(t, agent, false, "its CLI")
		wantIn(t, there, p.ann, "another browser")
		p.wantCLI(t, thereAgent, true, "its CLI")
		wantIn(t, early, p.ann, "a session from before the account")
	}},
	// Who signs out of a browser is done with the browser, and not with the
	// agents they let in from it.
	{"signed out by the person in this browser", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		here, window := h.browser(), h.browser()
		here.signIn("")
		window.signIn("")
		agent := h.cli()
		agent.login(here, "let in from here")
		// Approved, and not collected before the browser is out.
		waiting := h.cli()
		code := waiting.start("framy-cli/0.1.0", "server")
		if r := here.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
			t.Fatalf("approve: %d", r.code)
		}
		late := h.browser()
		begun := late.approve(late.startLogin(""))
		p.as(p.ann, accountSub, secondSID)
		there := h.browser()
		there.signIn("")
		early := p.old(t, p.ann)

		sid := func(c map[string]any) { c["sid"] = accountSID }
		own := map[string]any{"own": true}
		h.told(h.account.event(accountSub, eventLogout, own, sid))
		wantOut(t, here, "the browser")
		wantOut(t, window, "what else came of its session")
		p.wantCLI(t, agent, true, "a CLI let in from it")
		// It had not collected its token.
		waiting.b.bearer = waiting.wantPoll(code.DeviceCode, "").Token
		p.wantCLI(t, waiting, true, "the other CLI let in from it")
		wantIn(t, there, p.ann, "another browser")
		wantIn(t, early, p.ann, "a session from before the account")
		p.as(p.ann, accountSub, accountSID)
		if r := late.get(begun); r.location() != "/?sign_in=expired" {
			t.Errorf("a sign-in of the session that ended lands at %q", r.location())
		}

		// Ended by somebody else, from the list, it takes its programs along;
		// and everywhere is everywhere, whatever the event says besides.
		p.later(time.Second)
		second := func(c map[string]any) { c["sid"] = secondSID }
		thereAgent := h.cli()
		thereAgent.login(there, "let in from there")
		h.told(h.account.event(accountSub, eventLogout, map[string]any{"own": false}, second))
		p.wantCLI(t, thereAgent, false, "a CLI of a browser signed out from the list")
		p.wantCLI(t, agent, true, "the CLI of the first browser")
		h.told(h.account.event(accountSub, eventLogout, own))
		p.wantCLI(t, agent, false, "the CLI of the first browser, out everywhere")
		wantOut(t, early, "a session from before the account, out everywhere")
	}},
	// The account has made the token and framy has not made the session: an
	// event between the two finds nothing to end, and must not be lost.
	{"an event while the code is traded", func(t *testing.T, p *outPlace) {
		h := p.now
		var sid string
		merged := func(f *fakeIDP) map[string]any {
			return f.event(otherSub, eventMerged, map[string]any{"from": accountSub, "telegram_id": p.bob, "telegram_ids": []int64{p.bob, p.ann}})
		}
		for name, c := range map[string]struct {
			event  func(f *fakeIDP) map[string]any
			signed bool
		}{
			"out everywhere": {func(f *fakeIDP) map[string]any { return f.event(accountSub, eventLogout, nil) }, false},
			"out of this session": {func(f *fakeIDP) map[string]any {
				return f.event(accountSub, eventLogout, nil, func(c map[string]any) { c["sid"] = sid })
			}, false},
			"out of another session": {func(f *fakeIDP) map[string]any {
				return f.event(accountSub, eventLogout, nil, func(c map[string]any) { c["sid"] = secondSID })
			}, true},
			"out of this session, and the clock went on": {func(f *fakeIDP) map[string]any {
				return f.event(accountSub, eventLogout, nil, func(c map[string]any) { c["sid"], c["toe"] = sid, h.clock.Now().Add(-time.Second).Unix() })
			}, false},
			"another main Telegram": {func(f *fakeIDP) map[string]any {
				return f.event(accountSub, eventIdentities, map[string]any{"telegram_id": p.bob, "telegram_ids": []int64{p.ann, p.bob}})
			}, false},
			"the same main Telegram": {func(f *fakeIDP) map[string]any {
				return f.event(accountSub, eventIdentities, map[string]any{"telegram_id": p.ann, "telegram_ids": []int64{p.ann, p.bob}})
			}, true},
			"no Telegram any more": {func(f *fakeIDP) map[string]any {
				return f.event(accountSub, eventIdentities, map[string]any{"telegram_ids": []int64{}})
			}, false},
			"the account is gone":   {func(f *fakeIDP) map[string]any { return f.event(accountSub, eventDeleted, nil) }, false},
			"joined to another one": {merged, false},
			"out everywhere a moment before": {func(f *fakeIDP) map[string]any {
				return f.event(accountSub, eventLogout, nil, func(c map[string]any) { c["toe"] = h.clock.Now().Add(-time.Second).Unix() })
			}, true},
		} {
			p.later(time.Hour)
			sid = randHex()
			p.as(p.ann, accountSub, sid)
			b := h.browser()
			cb := b.approve(b.startLogin("/library"))
			h.account.beforeToken = func() { h.told(c.event(h.account)) }
			r := b.get(cb)
			h.account.beforeToken = nil
			if id, in := b.signedIn(); in != c.signed || in && id != p.ann {
				t.Errorf("%s: signed in %v as %d, want %v; lands at %q", name, in, id, c.signed, r.location())
			}
			if !c.signed && r.location() != "/?sign_in=expired" {
				t.Errorf("%s: lands at %q", name, r.location())
			}
			p.later(time.Second)
			// A session that ended has no more tokens: the next is another.
			p.as(p.ann, accountSub, randHex())
			if r := b.signIn("/library"); !strings.HasPrefix(r.location(), "/library") {
				t.Errorf("%s: the next sign-in lands at %q", name, r.location())
			}
		}
	}},
	// Between the account written down and the session: the last moment.
	{"an event as the session is made", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		b := h.browser()
		cb := b.approve(b.startLogin(""))
		people := h.auth.people
		h.auth.people = namedLate{people, func() { h.told(h.account.event(accountSub, eventLogout, nil)) }}
		r := b.get(cb)
		h.auth.people = people
		wantOut(t, b, "signed out as the session was made")
		if r.location() != "/?sign_in=expired" {
			t.Errorf("lands at %q", r.location())
		}
	}},
	{"an event about an earlier moment", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		b := h.browser()
		b.signIn("")
		main := func(id int64) map[string]any {
			return h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": id, "telegram_ids": []int64{p.ann, p.bob}})
		}
		p.later(time.Minute)
		toBob := main(p.bob)
		p.later(time.Minute)
		h.told(main(p.ann))
		h.told(toBob)
		wantIn(t, b, p.ann, "the main Telegram went there and back, and the first news came last")
		// The other way round it is the news.
		p.later(time.Minute)
		h.told(main(p.bob))
		wantOut(t, b, "another main Telegram")
	}},
	// Every Telegram of the account is the person, whichever framy opens as;
	// one that left the account is not.
	{"the other Telegrams of the account", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		h.browser().signIn("")
		identities := func(ids ...int64) {
			t.Helper()
			p.later(time.Second)
			h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": ids[0], "telegram_ids": ids}))
			p.later(time.Second)
		}
		second := p.old(t, p.bob)
		identities(p.ann, p.bob)
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantOut(t, second, "the second Telegram's session from before the account")
		p.later(time.Second)
		second = p.old(t, p.bob)
		identities(p.ann)
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantIn(t, second, p.bob, "a Telegram that is not the account's any more")
	}},
	// Then framy knows of it no more, and its sessions from before the account
	// name nothing else: the sign-out says itself whose it is.
	{"a Telegram is gone before the sign-out it came with", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		b := h.browser()
		b.signIn("")
		second := p.old(t, p.bob)
		out := h.account.event(accountSub, eventLogout, map[string]any{"telegram_ids": []int64{p.ann, p.bob}})
		h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": p.ann, "telegram_ids": []int64{p.ann}, "identities_version": 3}))
		p.later(time.Minute)
		after := p.old(t, p.bob)
		h.told(out)
		wantOut(t, b, "the account")
		wantOut(t, second, "the Telegram that is gone")
		wantIn(t, after, p.bob, "who came in with it after that")
	}},
	{"older news in the same second", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		h.browser().signIn("")
		news := func(version int, ids ...int64) map[string]any {
			return h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": p.ann, "telegram_ids": ids, "identities_version": version})
		}
		second := p.old(t, p.bob)
		h.told(news(7, p.ann))
		h.told(news(6, p.ann, p.bob))
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantIn(t, second, p.bob, "a Telegram that was removed, and the news from before that came last")
		h.told(news(8, p.ann, p.bob))
		p.later(time.Minute)
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantOut(t, second, "a Telegram that is there again")
	}},
	{"joined accounts are one person", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		h.browser().signIn("")
		p.as(p.bob, otherSub, secondSID)
		joined := h.browser()
		joined.signIn("")
		early, earlier := p.old(t, p.ann), p.old(t, p.bob)
		p.later(time.Second)
		h.told(h.account.event(accountSub, eventMerged, map[string]any{"from": otherSub, "telegram_id": p.ann, "telegram_ids": []int64{p.ann, p.bob}}))
		wantIn(t, joined, p.bob, "the account that was joined")
		p.later(time.Second)
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantOut(t, joined, "the account that was joined")
		wantOut(t, early, "the main Telegram from before the account")
		wantOut(t, earlier, "the other Telegram from before the account")
	}},
	{"joined accounts, and a Telegram that is gone since", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		h.browser().signIn("")
		p.as(p.bob, otherSub, secondSID)
		h.browser().signIn("")
		second := p.old(t, p.bob)
		ids := func(version int, more map[string]any, ids ...int64) map[string]any {
			body := map[string]any{"telegram_id": p.ann, "telegram_ids": ids, "identities_version": version}
			maps.Copy(body, more)
			return body
		}
		h.told(h.account.event(accountSub, eventIdentities, ids(9, nil, p.ann)))
		h.told(h.account.event(accountSub, eventMerged, ids(8, map[string]any{"from": otherSub}, p.ann, p.bob)))
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantIn(t, second, p.bob, "a Telegram that was removed before framy heard of the merge")
	}},
	// Another main Telegram, and two sign-ins at once: one is from before it.
	{"an older sign-in comes last", func(t *testing.T, p *outPlace) {
		h := p.now
		version := 5
		h.account.claims = func(c map[string]any) { c["identities_version"] = version }
		defer func() { h.account.claims = nil }()
		p.as(p.bob, accountSub, accountSID)
		b := h.browser()
		b.signIn("")
		version = 4
		p.as(p.ann, accountSub, secondSID)
		late := h.browser()
		if r := late.signIn(""); r.location() != "/?sign_in=expired" {
			t.Errorf("lands at %q", r.location())
		}
		wantOut(t, late, "the main Telegram from before")
		wantIn(t, b, p.bob, "the main Telegram of now")
		// The news of the older one shuts nobody out either, in that second.
		h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": p.ann, "telegram_ids": []int64{p.ann, p.bob}, "identities_version": 4}))
		version = 5
		p.as(p.bob, accountSub, secondSID)
		late.signIn("")
		wantIn(t, late, p.bob, "the next sign-in")
		wantIn(t, b, p.bob, "the main Telegram of now, after older news")
	}},
	{"as another Telegram, as the session is made", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		b, other := h.browser(), h.browser()
		cb := b.approve(b.startLogin(""))
		people := h.auth.people
		h.auth.people = namedLate{people, func() {
			h.auth.people = people
			p.as(p.bob, accountSub, secondSID)
			other.signIn("")
		}}
		r := b.get(cb)
		wantOut(t, b, "the Telegram from before")
		wantIn(t, other, p.bob, "the other Telegram")
		if r.location() != "/?sign_in=expired" {
			t.Errorf("lands at %q", r.location())
		}
	}},
	{"framy is disconnected", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		b, early := h.browser(), p.old(t, p.ann)
		b.signIn("")
		h.told(h.account.event(accountSub, eventLogout, map[string]any{"disconnected": true, "telegram_ids": []int64{p.ann}}))
		wantOut(t, b, "what came of the account")
		wantOut(t, early, "a session from before the account")
		// Nobody is known by the number any more, so nobody is another one.
		p.later(time.Second)
		p.as(p.bob, accountSub, secondSID)
		if r := b.signIn(""); r.location() != "/" {
			t.Errorf("lands at %q", r.location())
		}
	}},
	// The person may not want the account, and still use framy.
	{"the account is deleted", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		b := h.browser()
		b.signIn("")
		agent := h.cli()
		agent.login(b, "laptop")
		early := p.old(t, p.ann)
		h.told(h.account.event(accountSub, eventDeleted, nil))
		wantOut(t, b, "what came of the account")
		p.wantCLI(t, agent, false, "its CLI")
		wantIn(t, early, p.ann, "a session from before the account")
	}},
	{"framy's own sign out everywhere", func(t *testing.T, p *outPlace) {
		h := p.now
		p.as(p.ann, accountSub, accountSID)
		b, early := h.browser(), p.old(t, p.ann)
		b.signIn("")
		if r := b.do(http.MethodPost, "/auth/logout/all", ""); r.code != http.StatusOK {
			t.Fatalf("sign out everywhere: %d %s", r.code, r.body)
		}
		wantOut(t, b, "this browser")
		wantOut(t, early, "the session from before the account")
	}},
}

// namedLate runs a step where a sign-in writes the person's name.
type namedLate struct {
	People
	then func()
}

func (n namedLate) SetName(ctx context.Context, userID int64, name string) error {
	n.then()
	return n.People.SetName(ctx, userID, name)
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestSigningOutInTheAccount(t *testing.T) {
	for _, s := range outScenarios {
		t.Run(s.name, func(t *testing.T) {
			sessions, people := newMemSessions(), &memPeople{}
			s.run(t, &outPlace{
				now:    newHarness(t, withSessions(sessions), withPeople(people), withAccount()),
				before: newHarness(t, withSessions(sessions), withPeople(people)),
				ann:    testUserID, bob: otherTelegram,
			})
		})
	}
}

// Sign out on the site leads through the account, which ends its session in
// this browser and sends it back: the next person at a shared computer is in
// neither.
func TestSigningOutOfFramyEndsTheAccountsSessionHere(t *testing.T) {
	sessions := newMemSessions()
	h := newHarness(t, withSessions(sessions), withAccount())
	answer := func(r resp) (out SignedOut) {
		t.Helper()
		if r.code != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
			t.Fatalf("signed out: %d %s, Cache-Control %q", r.code, r.body, r.header.Get("Cache-Control"))
		}
		mustJSON(t, r.body, &out)
		return out
	}
	for _, target := range []string{"/auth/logout", "/auth/logout/all"} {
		b := h.browser()
		b.signIn("")
		out := answer(b.do(http.MethodPost, target, ""))
		wantOut(t, b, target)
		to, err := url.Parse(out.Account)
		if err != nil || !strings.HasPrefix(out.Account, h.account.URL+"/oauth/end_session?") || out.AccountOpen {
			t.Fatalf("%s: %+v, %v", target, out, err)
		}
		q := to.Query()
		if q.Get("id_token_hint") != h.account.lastIDToken() || q.Get("post_logout_redirect_uri") != testSiteURL || len(q) != 2 {
			t.Errorf("%s: %v", target, q)
		}
		if n := sessions.count(); n != 0 {
			t.Errorf("%s: %d sessions left", target, n)
		}
	}

	// The account is down: out of framy all the same, and told so. What framy
	// heard of it a moment ago does not count.
	b := h.browser()
	b.signIn("")
	h.account.mu.Lock()
	h.account.discovery = http.StatusBadGateway
	h.account.mu.Unlock()
	if out := answer(b.do(http.MethodPost, "/auth/logout", "")); out.Account != "" || !out.AccountOpen {
		t.Errorf("with the account down: %+v", out)
	}
	wantOut(t, b, "with the account down")
	h.account.mu.Lock()
	h.account.discovery = 0
	h.account.mu.Unlock()
	h.clock.Advance(failedFor + time.Second)
	b.signIn("")
	if q := h.account.lastAuthRequest(); q.Get("prompt") != "login" {
		t.Errorf("the next sign-in does not ask anew: %v", q)
	}

	// framy's database does not answer: nobody is told they are out.
	sessions.mu.Lock()
	sessions.err = errors.New("the database is down")
	sessions.mu.Unlock()
	if r := b.do(http.MethodPost, "/auth/logout", ""); r.code != http.StatusServiceUnavailable || r.cookie(SessionCookie) != nil {
		t.Errorf("with the database down: %d", r.code)
	}
	sessions.mu.Lock()
	sessions.err = nil
	sessions.mu.Unlock()

	// What did not come of the account in this browser says nothing of it: a
	// session from before it, a CLI, the Mini App, and nobody.
	before := newHarness(t, withSessions(sessions))
	early := before.browser()
	early.signIn("")
	early.h = h
	agent := h.cli()
	agent.login(b, "laptop")
	mini := h.browser()
	mini.bearer = h.mini(mini, signInitData(testBotToken, miniAppFields(h.clock.Now(), testUserID)), http.StatusOK)
	for name, who := range map[string]*browser{"a session from before the account": early, "a CLI": agent.b, "the Mini App": mini, "nobody": h.browser()} {
		if r := who.do(http.MethodPost, "/auth/logout", ""); r.code != http.StatusNoContent || r.body != "" {
			t.Errorf("%s: %d %s", name, r.code, r.body)
		}
	}
	wantIn(t, b, testUserID, "the browser that let the CLI in")
}

// An account that names no page to sign out on, or one of somebody else's, is
// still open.
func TestTheAccountsSignOutPageIsItsOwn(t *testing.T) {
	for name, page := range map[string]string{"none": "", "another site's": "https://evil.example/oauth/end_session"} {
		h := newHarness(t, withAccount())
		h.account.endSession = &page
		b := h.browser()
		b.signIn("")
		r := b.do(http.MethodPost, "/auth/logout", "")
		if r.code != http.StatusOK || strings.TrimSpace(r.body) != `{"account_open":true}` {
			t.Errorf("%s: %d %s", name, r.code, r.body)
		}
	}
}

// One sign-in is good for one return, whatever came of it. The cookie is the
// browser's to send again, and each time would be a request from framy to the
// account.
func TestASignInComesBackOnce(t *testing.T) {
	for name, c := range map[string]struct {
		opts []func(*harnessOpts)
		path string
	}{
		"the account": {[]func(*harnessOpts){withAccount()}, AsterfieldCallbackPath},
		"Telegram":    {nil, "/auth/callback"},
	} {
		h := newHarness(t, c.opts...)
		b := h.browser()
		cb := b.approve(b.startLogin(""))
		cookie, st := b.cookies[loginCookie], loginStateOf(t, b)
		rubbish := c.path + "?" + url.Values{"code": {"rubbish"}, "state": {st.State}, "iss": {h.provider().URL}}.Encode()
		for range 100 {
			b.cookies[loginCookie] = cookie
			b.get(rubbish)
		}
		if n := h.provider().tokenRequestCount(); n != 1 {
			t.Errorf("%s: %d codes traded for one sign-in", name, n)
		}
		// The good code is late as well.
		b.cookies[loginCookie] = cookie
		if r := b.get(cb); r.location() != "/?sign_in=expired" || h.provider().tokenRequestCount() != 1 {
			t.Errorf("%s: the good code after that: %q", name, r.location())
		}
		// A refusal is a return too.
		b.startLogin("")
		cookie, st = b.cookies[loginCookie], loginStateOf(t, b)
		b.get(c.path + "?" + url.Values{"error": {"access_denied"}, "state": {st.State}}.Encode())
		b.cookies[loginCookie] = cookie
		b.get(c.path + "?" + url.Values{"code": {"x"}, "state": {st.State}, "iss": {h.provider().URL}}.Encode())
		if n := h.provider().tokenRequestCount(); n != 1 {
			t.Errorf("%s: a sign-in that was called off traded a code", name)
		}
		if r := b.signIn(""); r.location() != "/" {
			t.Errorf("%s: the next sign-in: %q", name, r.location())
		}
	}
}

// rubbish is a stranger's return to framy from an address of their own, with a
// code nobody gave them: as far as the limits let it come.
func (h *harness) rubbish(from string) resp {
	b := h.browser()
	to, err := url.Parse(b.do(http.MethodGet, "/auth/login", "", "CF-Connecting-IP", from).location())
	if err != nil || to.Query().Get("state") == "" {
		return resp{}
	}
	q := url.Values{"code": {"rubbish"}, "state": {to.Query().Get("state")}, "iss": {h.provider().URL}}
	path := AsterfieldCallbackPath
	if h.account == nil {
		path = "/auth/callback"
	}
	return b.do(http.MethodGet, path+"?"+q.Encode(), "", "CF-Connecting-IP", from)
}

// both runs a test of the sign-in at the account and at Telegram.
func both(t *testing.T, test func(t *testing.T, with ...func(*harnessOpts))) {
	t.Run("the account", func(t *testing.T) { test(t, withAccount()) })
	t.Run("Telegram", func(t *testing.T) { test(t) })
}

// The reviewer's flood: 90 networks, each within its own limit, bring codes
// nobody gave them for half a minute. It refused 28 sign-ins of 42.
func TestRubbishCodesShutNobodyOut(t *testing.T) {
	both(t, func(t *testing.T, with ...func(*harnessOpts)) {
		h := newHarness(t, append(with, withRealLimits(), withTrustedProxy())...)
		refused, people := 0, 0
		signIn := func() {
			people++
			from := fmt.Sprintf("2001:db8:aaaa:%x::1", people)
			b := h.browser()
			login := b.do(http.MethodGet, "/auth/login?return_to=/library", "", "CF-Connecting-IP", from)
			if r := b.do(http.MethodGet, b.approve(login.location()), "", "CF-Connecting-IP", from); r.location() != "/library" {
				refused++
			}
		}
		for second := range 30 {
			for network := range 90 {
				// What its limit lets it: five at once, and one in six seconds.
				from := fmt.Sprintf("2001:db8:bbbb:%x::1", network)
				for n := 0; second == 0 && n < 5 || second > 0 && n < 1 && second%6 == network%6; n++ {
					h.rubbish(from)
				}
				if people < 42 && (network == 30 || network == 60 && second%2 == 0) {
					signIn()
				}
			}
			h.clock.Advance(time.Second)
		}
		if n := h.provider().tokenRequestCount() - people; n < 600 {
			t.Errorf("no flood: %d made-up codes traded", n)
		}
		if people != 42 || refused != 0 {
			t.Errorf("%d of %d sign-ins refused", refused, people)
		}
	})
}

// Codes are traded side by side, so many at once. Whoever comes then waits for
// a place, and not for long.
func TestTradedCodesWaitForAPlace(t *testing.T) {
	both(t, func(t *testing.T, with ...func(*harnessOpts)) {
		h := newHarness(t, with...)
		up := h.auth.telegram
		if h.auth.account != nil {
			up = h.auth.account
		}
		up.places, up.wait = make(chan struct{}, 2), 20*time.Millisecond
		up.places <- struct{}{}
		up.places <- struct{}{}
		if r := h.browser().signIn("/library"); r.location() != "/?sign_in=unavailable" || h.provider().tokenRequestCount() != 0 {
			t.Errorf("no place: %q, %d codes traded", r.location(), h.provider().tokenRequestCount())
		}
		up.wait = time.Minute
		go func() {
			time.Sleep(20 * time.Millisecond)
			<-up.places
		}()
		if r := h.browser().signIn("/library"); r.location() != "/library" {
			t.Errorf("a place came free: %q", r.location())
		}
		// A refused code gives its place back as well.
		for range 5 {
			h.rubbish("")
		}
		if n := len(up.places); n != 1 {
			t.Errorf("%d places taken, want the one of this test", n)
		}
	})
}

// Every event comes from the account's one address, and many people may sign
// out at once: only a token that is not the account's counts.
func TestManyEventsDoNotDelayTheNext(t *testing.T) {
	h := newHarness(t, withAccount(), withRealLimits(), withTrustedProxy())
	b := h.browser()
	b.signIn("")
	for i := range 600 {
		sid := func(c map[string]any) { c["sid"] = randHex() }
		if r := h.event(h.account.event(otherSub, eventLogout, nil, sid)); r.code != http.StatusNoContent {
			t.Fatalf("event %d: %d %s", i+1, r.code, r.body)
		}
	}
	h.told(h.account.event(accountSub, eventLogout, nil))
	wantOut(t, b, "signed out after 600 others")

	bad := func(from string) int {
		return h.browser().do(http.MethodPost, AsterfieldEventsPath, url.Values{"logout_token": {"made.up.token"}}.Encode(),
			"Content-Type", "application/x-www-form-urlencoded", "CF-Connecting-IP", from).code
	}
	refused := 0
	for range 300 {
		if bad("198.51.100.7") == http.StatusBadRequest {
			refused++
		}
	}
	if refused != 60 || bad("198.51.100.7") != http.StatusTooManyRequests {
		t.Errorf("%d events that are not the account's were refused before it was too much, want 60", refused)
	}
	// Also from there a good one is heard: it can be somebody in the same
	// network as the account who sends the others.
	good := url.Values{"logout_token": {signEvent(t, h.account.event(accountSub, eventLogout, nil))}}.Encode()
	if r := h.browser().do(http.MethodPost, AsterfieldEventsPath, good,
		"Content-Type", "application/x-www-form-urlencoded", "CF-Connecting-IP", "198.51.100.7"); r.code != http.StatusNoContent {
		t.Errorf("a sign-out after them: %d", r.code)
	}
}

// The sign-ins that came back are forgotten when their cookie is too old, and
// the memory of them has an end.
func TestSpentSignInsAreForgotten(t *testing.T) {
	h := newHarness(t, withAccount())
	now := h.clock.Now()
	if st := (loginState{State: "one", At: now.Unix()}); !h.auth.spend(st) || h.auth.spend(st) {
		t.Error("a sign-in is not good for exactly one return")
	}
	for i := range maxCached {
		h.auth.spent[string(rune('a'+i%26))+randHex()] = now.Add(-time.Minute)
	}
	h.auth.spend(loginState{State: "two", At: now.Unix()})
	if n := len(h.auth.spent); n != 2 || h.auth.spend(loginState{State: "one", At: now.Unix()}) {
		t.Errorf("%d sign-ins kept, and the first is good again", n)
	}
}

// A newer account may tell of things framy does not know.
func TestAnEventFramyDoesNotKnow(t *testing.T) {
	h := newHarness(t, withAccount())
	b := h.browser()
	b.signIn("")
	h.told(h.account.event(accountSub, "https://asterfield.dev/events/new", map[string]any{"from": 1}))
	wantIn(t, b, testUserID, "after an event framy does not know")
	if n := len(h.sessions.(*memSessions).events); n != 0 {
		t.Errorf("%d events kept", n)
	}
}
