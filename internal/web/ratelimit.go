// SPDX-License-Identifier: Apache-2.0

package web

import (
	"cmp"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// Cloudflare Free gives one rate-limit rule, so the limits live here: a token
// bucket per address and, once sign-in exists, per person (x/time/rate). They
// are in memory, which is enough for one process; a restart gives everyone a
// full bucket. Quotas that must survive a restart are counted from Postgres,
// not here.
//
// Every request is counted in the default class by address. A route in
// another class is counted in that class as well, so a burst of job
// creations also uses the visitor's general allowance. A route with
// CountRefused is in neither until it refuses a request.

// Class is a kind of route with its own limits.
type Class string

const (
	// ClassDefault is every route, by address.
	ClassDefault Class = "default"
	// ClassAuth is sign-in and the OAuth callbacks: /auth and /oauth.
	ClassAuth Class = "auth"
	// ClassSilent is a sign-in the page began by itself (`silent=1`) and its
	// way back. Everybody signed in to the Asterfield account makes one as
	// they open the site, so behind a carrier's address they would else use up
	// the tries of whoever presses Sign in there.
	ClassSilent Class = "silent"
	// ClassMiniApp is the Mini App's sign-in, POST /auth/miniapp. It checks
	// an HMAC, so there is nothing to guess, and everyone who opens the Mini
	// App calls it, many of them from behind one carrier address.
	ClassMiniApp Class = "miniapp"
	// ClassDeviceStart is POST /auth/device, which starts a device sign-in
	// for the CLI: the one route that writes a row for nobody signed in, so
	// it is held tighter than the rest of /auth.
	ClassDeviceStart Class = "device_start"
	// ClassDevicePoll is the CLI's polling of a device sign-in, POST
	// /auth/device/token: one poll per interval of each device code, with a
	// burst of 2 for a timer or a network that jitters. It is counted by the
	// key the route names (KeyedBy, the device code), not by address: behind
	// a carrier's NAT or a cloud sandbox many CLIs poll from one address and
	// must not starve each other. Over it, the route answers RFC 8628's
	// slow_down (OnLimitWith), never a 429.
	ClassDevicePoll Class = "device_poll"
	// ClassDevice is the routes that read and answer a device's user code,
	// /api/device. Eight letters of twenty alive for ten minutes are out of
	// reach of a guess at this rate, by address and by person, since a
	// person signed in could otherwise try codes from many addresses.
	ClassDevice Class = "device"
	// ClassUpload is the routes that take a photo or a clip, or make one.
	ClassUpload Class = "upload"
	// ClassJob is the routes that start a generation.
	ClassJob Class = "job"
	// ClassHook is /hooks, the providers' webhooks.
	ClassHook Class = "hook"
	// ClassEvent is the Asterfield account's events, counted when refused
	// (CountRefused): a good one is never turned away, and somebody's loop
	// hears that it is too much.
	ClassEvent Class = "event"
	// ClassHealth is /healthz, which pings the database.
	ClassHealth Class = "health"
	// ClassCLI is the builds of the framy CLI, /cli/<version>/<name>: about
	// 7 MB each, so one address cannot take the home server's uplink.
	ClassCLI Class = "cli"
	// ClassSample is the voice samples, /api/voice-samples: public data of the
	// makers, answered with a list or a redirect to the file in R2, which
	// serves the bytes. The picker plays a few voices in a row, one request
	// each, so the limit is by address and generous, and one address cannot
	// make framy sign links without end.
	ClassSample Class = "sample"
)

// classOfPath gives a route its class from its path when Limit does not.
func classOfPath(p string) Class {
	switch {
	case p == "/auth/miniapp":
		return ClassMiniApp
	case p == "/auth/device":
		return ClassDeviceStart
	case p == "/auth/device/token":
		return ClassDevicePoll
	case underPath(p, "/auth"), underPath(p, "/oauth"):
		return ClassAuth
	case underPath(p, "/api/device"):
		return ClassDevice
	case underPath(p, "/hooks"):
		return ClassHook
	case p == "/healthz":
		return ClassHealth
	}
	return ClassDefault
}

// Bucket is a token bucket: Burst requests at once, then Rate per second. A
// zero Bucket is no limit.
type Bucket struct {
	Rate  rate.Limit
	Burst int
}

func perSecond(n float64, burst int) Bucket   { return Bucket{rate.Limit(n), burst} }
func perMinute(n float64, burst int) Bucket   { return Bucket{rate.Limit(n / 60), burst} }
func every(d time.Duration, burst int) Bucket { return Bucket{rate.Every(d), burst} }

// DevicePollEvery is the interval a device sign-in tells the CLI to poll
// at, and the rate of ClassDevicePoll's bucket per device code.
const DevicePollEvery = 5 * time.Second

// ClassLimit is what a class allows one address, one person and one key
// the route names (KeyedBy).
type ClassLimit struct{ IP, Person, Key Bucket }

// Limits maps a class to its limit.
type Limits map[Class]ClassLimit

// DefaultLimits are the starting numbers. Address buckets are generous, since
// a mobile carrier puts many people behind one address; the strict ones are
// the routes that cost money or guess secrets. They are guesses until real
// traffic says otherwise.
func DefaultLimits() Limits {
	return Limits{
		ClassDefault:     {IP: perSecond(30, 120)},
		ClassAuth:        {IP: perMinute(20, 10)},
		ClassSilent:      {IP: perMinute(60, 60)},
		ClassMiniApp:     {IP: perMinute(120, 60)},
		ClassDeviceStart: {IP: perMinute(6, 3)},
		ClassDevicePoll:  {Key: every(DevicePollEvery, 2)},
		ClassDevice:      {IP: perMinute(20, 10), Person: perMinute(10, 5)},
		// A run takes up to 70 files (internal/api, maxInputs), each a request
		// or two of this class, and they go up at one press.
		ClassUpload: {IP: perMinute(80, 110), Person: perMinute(40, 100)},
		ClassJob:    {IP: perMinute(20, 20), Person: perMinute(10, 10)},
		ClassHook:   {IP: perSecond(20, 100)},
		ClassEvent:  {IP: perMinute(60, 60)},
		ClassHealth: {IP: perSecond(1, 10)},
		ClassCLI:    {IP: perMinute(30, 20)},
		ClassSample: {IP: perMinute(120, 60)},
	}
}

// classLimiter holds the buckets of one class; a nil set is no limit.
type classLimiter struct{ ip, person, key *bucketSet }

func newLimiters(override Limits) (map[Class]*classLimiter, error) {
	merged := DefaultLimits()
	for c, l := range override {
		if _, ok := merged[c]; !ok {
			return nil, fmt.Errorf("web: unknown rate class %q", c)
		}
		merged[c] = l
	}
	out := make(map[Class]*classLimiter, len(merged))
	for c, l := range merged {
		out[c] = &classLimiter{ip: newBucketSet(l.IP), person: newBucketSet(l.Person), key: newBucketSet(l.Key)}
	}
	return out, nil
}

// limited counts the request in the class and, when it is over, answers 429,
// or what the route asked for instead (OnLimit, OnLimitWith), and reports
// true. o is the route's options; nil for the default class, which every
// request is counted in before it reaches a route.
func (s *Server) limited(w http.ResponseWriter, r *http.Request, class Class, o *routeOptions) bool {
	cl := s.limits[class]
	now := s.now()
	if cl.ip != nil {
		if ok, wait := cl.ip.take(bucketKey(ClientIP(r)), now); !ok {
			s.tooMany(w, r, class, wait, o)
			return true
		}
	}
	if cl.person != nil && s.person != nil {
		if id := s.person(r); id != "" {
			if ok, wait := cl.person.take(id, now); !ok {
				s.tooMany(w, r, class, wait, o)
				return true
			}
		}
	}
	if cl.key != nil && o != nil && o.key != nil {
		if k := o.key(r); k != "" {
			if ok, wait := cl.key.take(k, now); !ok {
				s.tooMany(w, r, class, wait, o)
				return true
			}
		}
	}
	return false
}

// refused counts a request a route with CountRefused answered with 400, and is
// how long its address has to wait when that was one too many.
func (s *Server) refused(r *http.Request, class Class) time.Duration {
	ok, wait := s.limits[class].ip.take(bucketKey(ClientIP(r)), s.now())
	if ok {
		return 0
	}
	metrics.HTTPRateLimited.Inc(string(class))
	return max(wait, time.Second)
}

func retryAfter(wait time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(wait.Seconds()))))
}

func (s *Server) tooMany(w http.ResponseWriter, r *http.Request, class Class, wait time.Duration, o *routeOptions) {
	metrics.HTTPRateLimited.Inc(string(class))
	if o == nil {
		o = s.refusalOf(r)
	}
	if o != nil && o.limitedWith != nil {
		o.limitedWith.ServeHTTP(w, r)
		return
	}
	if o != nil && o.limitedTo != "" {
		w.Header().Set("Location", o.limitedTo)
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	w.Header().Set("Retry-After", retryAfter(wait))
	http.Error(w, "too many requests", http.StatusTooManyRequests)
}

// refusalOf finds the OnLimitWith of the route r is going to, for a refusal
// of the default class, which counts r before its route is known. The mux
// is asked only when some route has one and r was refused.
func (s *Server) refusalOf(r *http.Request) *routeOptions {
	if len(s.refusals) == 0 {
		return nil
	}
	_, pattern := s.mux.Handler(r)
	if h := s.refusals[pattern]; h != nil {
		return &routeOptions{limitedWith: h}
	}
	return nil
}

// maxKeys bounds one bucket set. Behind Cloudflare an address cannot be
// invented, so reaching it takes an attack from this many addresses. The set
// then makes room by dropping the buckets that are nearest to full, which
// are the ones closest to what a new visitor gets anyway; the buckets of
// whoever has used the allowance up stay until they refill, so filling the
// set never gives anyone a fresh allowance.
const maxKeys = 200_000

// evictShare is the part of a full set dropped at once, so that the scan
// that picks it is paid for once per many new visitors.
const evictShare = 10

// sweepEvery is how often buckets that have refilled are dropped. A full
// bucket is the same as a new one, so nothing is lost.
const sweepEvery = time.Minute

// bucketSet is one limiter per key. There is no goroutine: the set sweeps
// itself on the way through, so there is nothing to stop.
type bucketSet struct {
	mu      sync.Mutex
	b       Bucket
	m       map[string]*rate.Limiter
	max     int
	sweepAt time.Time
}

func newBucketSet(b Bucket) *bucketSet {
	if b.Rate <= 0 || b.Burst <= 0 {
		return nil
	}
	return &bucketSet{b: b, m: map[string]*rate.Limiter{}, max: maxKeys}
}

// take spends one token of key's bucket. When there is none it spends nothing
// and says how long until there is.
func (s *bucketSet) take(key string, now time.Time) (bool, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !now.Before(s.sweepAt) {
		s.sweep(now)
	}
	l := s.m[key]
	if l == nil {
		if len(s.m) >= s.max {
			s.makeRoom(now)
		}
		l = rate.NewLimiter(s.b.Rate, s.b.Burst)
		s.m[key] = l
	}
	res := l.ReserveN(now, 1)
	if !res.OK() {
		return false, time.Second
	}
	if wait := res.DelayFrom(now); wait > 0 {
		res.CancelAt(now)
		return false, wait
	}
	return true, 0
}

func (s *bucketSet) sweep(now time.Time) {
	s.sweepAt = now.Add(sweepEvery)
	for k, l := range s.m {
		if l.TokensAt(now) >= float64(s.b.Burst) {
			delete(s.m, k)
		}
	}
}

// makeRoom frees space in a full set: first the buckets that have refilled,
// and when that is not enough, the tenth with the most tokens left.
func (s *bucketSet) makeRoom(now time.Time) {
	s.sweep(now)
	if len(s.m) < s.max {
		return
	}
	type held struct {
		key    string
		tokens float64
	}
	all := make([]held, 0, len(s.m))
	for k, l := range s.m {
		all = append(all, held{k, l.TokensAt(now)})
	}
	slices.SortFunc(all, func(a, b held) int { return cmp.Compare(b.tokens, a.tokens) })
	for _, h := range all[:max(1, len(all)/evictShare)] {
		delete(s.m, h.key)
	}
}

// size is the number of keys held, for tests.
func (s *bucketSet) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}
