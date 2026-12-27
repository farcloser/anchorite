package ask

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.farcloser.world/xhttp"
	"go.farcloser.world/xhttp/limit"
	"go.farcloser.world/xhttp/retry"

	"go.farcloser.world/anchorite/internal/config"
)

// The two schemes of a web address.
const (
	plain  = "http"
	secure = "https"
)

const (
	// inFlight is the most requests a run has in flight, across all hosts.
	inFlight = 16
	// mostHops is the most redirects a run follows from one address.
	mostHops = 10
	// page is what a request for a page accepts, as a browser's does: a host
	// may answer one that does not ask for HTML as if the page were not there.
	page = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
)

// Settings is what a run asks the web under.
type Settings struct {
	// Config has how long a request may take, how long before an address is
	// asked again, and the pace of each host.
	Config *config.Config
	// Patience is how long the asking may take.
	Patience time.Duration
	// Agent is the User-Agent of every request.
	Agent string
	// GitHub is where the links to GitHub are asked.
	GitHub GitHub
}

// Asked is what a run got from the web.
type Asked struct {
	// Replies has the reply for each address.
	Replies map[string]Reply
	// Rejected says that GitHub does not take the run's token.
	Rejected bool
}

// Request is one request a run made, and what came back.
type Request struct {
	// At is when the request was sent.
	At  time.Time
	URL string
	// Status is the reply's, and zero when there was none.
	Status int
	// Detail is the status in words, or why there was no reply.
	Detail string
}

// The ends of the detail of an address that was not asked as often as a run
// asks one, each followed by what ended the run.
const (
	noRequest       = "no request"
	noSecondRequest = "no second request"
	noMoreRequest   = "no further request"

	// Spent and Interrupted are the two things that end a run before every
	// address has its answer.
	Spent       = "the patience was spent"
	Interrupted = "the run was interrupted"
)

// Web asks every address, each once and an unanswered one a second time, and
// returns the reply for each. With a token, a link to GitHub of a shape its
// API answers for is asked of the API. It returns when every address has its
// answer, when the patience is spent, or when ctx is done.
func Web(ctx context.Context, settings Settings, addresses []string) Asked {
	end := time.Now().Add(settings.Patience)

	within, cancel := context.WithDeadline(ctx, end)
	defer cancel()

	run := &asking{
		settings: settings,
		carrier: xhttp.NewTransport(xhttp.Config{
			TLS:          xhttp.Legacy,
			Certificates: xhttp.AnyKeys,
			Cleartext:    true,
			UserAgent:    settings.Agent,
		}),
		places: make(chan struct{}, inFlight),
		end:    end,
		hosts:  map[string]*host{},
		names:  names{firsts: len(addresses), known: make(chan struct{})},
	}
	run.trace = &httptrace.ClientTrace{DNSDone: run.names.resolved}

	met := make([]found, len(addresses))
	out := Asked{Replies: make(map[string]Reply, len(addresses))}

	var (
		asked sync.WaitGroup
		// links is the links the API is asked about, and where is the
		// position of each among the addresses.
		links []shaped
		where []int
	)

	for position, address := range addresses {
		if link, is := settings.GitHub.shape(address); is && settings.GitHub.Token != "" {
			links, where = append(links, link), append(where, position)

			continue
		}

		asked.Go(func() { met[position] = run.target(within, address, true) })
	}

	for start := 0; start < len(links); start += perRequest {
		end := min(start+perRequest, len(links))

		asked.Go(func() {
			for at, told := range run.github(within, links[start:end]) {
				met[where[start+at]] = told
			}
		})
	}

	asked.Wait()

	over := Spent
	if ctx.Err() != nil {
		over = Interrupted
	}

	given := run.names.gave()

	for position, address := range addresses {
		out.Replies[address] = met[position].reply(given, over)
	}

	out.Rejected = run.rejected.Load()

	return out
}

// asking is one run's requests to the web.
type asking struct {
	settings Settings
	// carrier sends every request, and places holds the run to inFlight of
	// them at once.
	carrier http.RoundTripper
	places  chan struct{}
	// end is when the patience is spent.
	end   time.Time
	trace *httptrace.ClientTrace

	mu    sync.Mutex
	hosts map[string]*host

	names names

	// rejected says that GitHub does not take the token: no other request
	// goes to its API.
	rejected atomic.Bool
}

// host is a scheme, a name and a port: what a pace and a rate limit are of.
type host struct {
	// carry gives the run's carrier the requests to this host, in its pace.
	carry http.RoundTripper
	// interval is the least time between two requests to the host.
	interval time.Duration

	mu sync.Mutex
	// until is when a rate limit of the host's ends, and next when its
	// interval lets a request leave.
	until, next time.Time
}

func (h *host) pause(until time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if until.After(h.until) {
		h.until = until
	}
}

// opens returns when a request may next leave for the host.
func (h *host) opens() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.next.After(h.until) {
		return h.next
	}

	return h.until
}

// leaves says whether a request may leave for the host now, and counts the
// host's interval from now when it may.
func (h *host) leaves(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	if now.Before(h.until) || now.Before(h.next) {
		return false
	}

	h.next = now.Add(h.interval)

	return true
}

var (
	// errLate is a wait that reaches past the end of the run, and is not made.
	errLate = errors.New("past the end of the run")
	// errUnnoted is a request that did not come from the run's own asking.
	errUnnoted = errors.New("a request with nothing to note it in")
)

// sleep waits until a time. A time past the end of the run is not waited
// for.
func (a *asking) sleep(ctx context.Context, until time.Time) error {
	if until.After(a.end) {
		return errLate
	}

	timer := time.NewTimer(time.Until(until))
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx) //nolint:wrapcheck // the context's own error, which no caller reads
	}
}

// open waits until a request may leave for the host: under no rate limit,
// and its interval after the request before.
func (a *asking) open(ctx context.Context, at *host) error {
	for until := at.opens(); time.Now().Before(until); until = at.opens() {
		if err := a.sleep(ctx, until); err != nil {
			return err
		}
	}

	return ctx.Err() //nolint:wrapcheck // the context's own error, which no caller reads
}

// host returns the host of an address, with its pace.
func (a *asking) host(address *url.URL) *host {
	name := strings.ToLower(address.Hostname())
	if strings.Contains(name, ":") {
		name = "[" + name + "]"
	}

	port := address.Port()
	if port == "" {
		port = "80"
		if address.Scheme == secure {
			port = "443"
		}
	}

	key := address.Scheme + "://" + name + ":" + port

	a.mu.Lock()
	defer a.mu.Unlock()

	if known, is := a.hosts[key]; is {
		return known
	}

	pace := a.settings.Config.Pace(name, port)
	named := &host{interval: pace.Interval}
	// The places of a host are taken first and the run's last: a request
	// that waits for its host holds nothing another host could use. The
	// interval is the sender's to count, where a request leaves: xhttp's
	// spacing counts at its own gate, before the waits of the sender.
	named.carry = limit.Parallel(&sender{asking: a, host: named}, pace.Parallel)
	a.hosts[key] = named

	return named
}

// sent is what a sender notes of a request, for the one that made it.
type sent struct {
	// at is when the request was given to the carrier, and zero for a
	// request that never was.
	at time.Time
	// limit is how long the reply was given, and late whether it took
	// longer.
	limit time.Duration
	late  bool
	// arrived is given a reply and its body while the request still holds
	// its place, in place of the rule that pauses a host of the web.
	arrived func(status int, header http.Header, body []byte)
	body    []byte
}

type sentKey struct{}

// sender gives the run's carrier one host's requests: each once its host is
// under no rate limit and the run has a place, with the time a reply may
// take. The reply's body is not read.
type sender struct {
	asking *asking
	host   *host
}

// RoundTrip implements http.RoundTripper.
func (s *sender) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()

	note, noted := ctx.Value(sentKey{}).(*sent)
	if !noted {
		return nil, errUnnoted
	}

	if err := s.place(ctx); err != nil {
		return nil, err
	}

	defer func() { <-s.asking.places }()

	now := time.Now()
	if !now.Before(s.asking.end) {
		return nil, errLate
	}

	note.at, note.limit = now, min(s.asking.settings.Config.Timeout, s.asking.end.Sub(now))

	limited, cancel := context.WithTimeout(ctx, note.limit)
	defer cancel()

	resp, err := s.asking.carrier.RoundTrip(req.WithContext(limited))
	if err == nil && note.arrived != nil {
		// The body is read under the reply's own limit.
		note.body, err = io.ReadAll(io.LimitReader(resp.Body, mostReply))
		if err != nil {
			_ = resp.Body.Close()
		}
	}

	if err != nil {
		note.late = errors.Is(limited.Err(), context.DeadlineExceeded)

		return nil, err //nolint:wrapcheck // the carrier's own error, unchanged
	}

	// The host is paused before the request gives its place back: the next
	// request to the host, which may be waiting for that place, finds the
	// pause.
	if note.arrived != nil {
		note.arrived(resp.StatusCode, resp.Header, note.body)
	} else {
		s.paced(resp)
	}

	_ = resp.Body.Close()
	resp.Body = http.NoBody

	return resp, nil
}

// place takes one of the run's places for a request, once its host lets one
// leave, and takes the host's turn with it.
func (s *sender) place(ctx context.Context) error {
	for {
		if err := s.asking.open(ctx, s.host); err != nil {
			return err
		}

		select {
		case s.asking.places <- struct{}{}:
		case <-ctx.Done():
			return context.Cause(ctx) //nolint:wrapcheck // the context's own error, which no caller reads
		}

		// A rate limit may have come while the request waited for its place,
		// and another request may have left.
		if s.host.leaves(time.Now()) {
			return nil
		}

		<-s.asking.places
	}
}

// paced pauses the host of a reply that is a rate limit: until the time the
// reply gives, or for `again`.
func (s *sender) paced(resp *http.Response) {
	if !tooFast(resp.StatusCode, resp.Header) {
		return
	}

	wait, told := retry.After(resp.Header)
	if !told {
		wait = s.asking.settings.Config.Again
	}

	s.host.pause(time.Now().Add(wait))
}

// exchange is one request, and what came back.
type exchange struct {
	Request

	header http.Header
	// body is the reply's, for a call that reads it.
	body []byte
	// failed says that there was no reply, and noName that the resolver said
	// the host's name does not exist.
	failed, noName bool
}

// call is one request to send.
type call struct {
	address *url.URL
	// hop says that a redirect led to the address.
	hop bool
	// query is what a request to GitHub's API posts, with the token.
	// arrived is given its reply, body included, before any other request
	// goes to the API.
	query   []byte
	arrived func(status int, header http.Header, body []byte)
}

// request sends one request, and returns false for one that the end of the
// run came before.
func (a *asking) request(ctx context.Context, asked call) (exchange, bool) {
	address, hop := asked.address, asked.hop
	got := exchange{URL: address.String()}
	note := &sent{arrived: asked.arrived}
	ctx = context.WithValue(httptrace.WithClientTrace(ctx, a.trace), sentKey{}, note)

	req := (&http.Request{
		Method: http.MethodGet, URL: address, Header: http.Header{},
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
	}).WithContext(ctx)

	if asked.query == nil {
		req.Header.Set("Accept", page)
	} else {
		req.Method = http.MethodPost
		req.Body = io.NopCloser(bytes.NewReader(asked.query))
		req.ContentLength = int64(len(asked.query))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "bearer "+a.settings.GitHub.Token)
	}

	resp, err := a.host(address).carry.RoundTrip(req)
	if err == nil {
		// The sender closed it, and left one with nothing to read.
		_ = resp.Body.Close()
	}

	if note.at.IsZero() {
		return got, false
	}

	got.At = note.at.UTC()

	if err != nil {
		got.failed = true
		got.Detail, got.noName = failure(ctx, err, address, note)

		// A failure does not name the address it is of as a reply does, but
		// the resolver's, which names the host.
		if _, named := errors.AsType[*net.DNSError](err); hop && !named {
			got.Detail += " (asking " + got.URL + ")"
		}

		return got, true
	}

	got.Status, got.header, got.body = resp.StatusCode, resp.Header, note.body
	got.Detail = http.StatusText(resp.StatusCode)

	return got, true
}

// failure says why a request had no reply, and whether the reason is that
// the resolver said the host's name does not exist.
func failure(ctx context.Context, err error, address *url.URL, note *sent) (why string, noName bool) {
	if note.late {
		return "no reply within " + note.limit.Round(time.Millisecond).String(), false
	}

	if ctx.Err() != nil {
		return "no reply before " + Interrupted, false
	}

	if dns, is := errors.AsType[*net.DNSError](err); is {
		// Through a proxy the resolver is asked for the proxy's name.
		if dns.IsNotFound && strings.EqualFold(strings.TrimSuffix(dns.Name, "."), address.Hostname()) {
			return "the name " + dns.Name + " does not exist", true
		}

		return "the name " + dns.Name + " did not resolve", false
	}

	_, untrusted := errors.AsType[*tls.CertificateVerificationError](err)
	if untrusted || errors.Is(err, xhttp.ErrHandshakeRefused) || errors.Is(err, xhttp.ErrHandshakeInterrupted) ||
		errors.Is(err, xhttp.ErrWeakKey) {
		return "the TLS handshake did not complete: " + err.Error(), false
	}

	if dial, is := errors.AsType[*net.OpError](err); is && dial.Op == "dial" {
		return "no connection: " + dial.Err.Error(), false
	}

	return "no reply: " + err.Error(), false
}

// verdict is what one reply says of an address.
type verdict struct {
	answer Answer
	noName bool
	// what is what came back as the report says it of a dead or a refused
	// link, and short as it says it of an unanswered one.
	what, short string
	// next is where a redirect leads.
	next *url.URL
}

// tooFast says whether a reply is a rate limit: its host saying that it is
// asked too fast.
func tooFast(status int, header http.Header) bool {
	return status == http.StatusTooManyRequests ||
		(status == http.StatusForbidden || status == http.StatusServiceUnavailable) && header.Get("Retry-After") != ""
}

// sorted gives a reply the first row of the design's table it fits.
func sorted(address *url.URL, got exchange) verdict {
	if got.failed {
		return verdict{answer: Unanswered, noName: got.noName, what: got.Detail, short: got.Detail}
	}

	said := verdict{short: strconv.Itoa(got.Status)}
	said.what = strings.TrimSpace(said.short + " " + got.Detail)

	const (
		redirects = 300
		clientErr = 400
		serverErr = 500
		beyond    = 600
	)

	switch {
	case got.Status >= http.StatusOK && got.Status < redirects:
		said.answer = Alive
	case got.Status >= redirects && got.Status < clientErr:
		return redirected(address, got, said)
	case tooFast(got.Status, got.header):
		said.answer = Unanswered
	case got.Status == http.StatusUnauthorized || got.Status == http.StatusForbidden:
		said.answer = Refused
	case got.Status == http.StatusRequestTimeout || got.Status >= serverErr && got.Status < beyond:
		said.answer = Unanswered
	default:
		said.answer = Dead
	}

	return said
}

// redirected is the verdict of a 3xx: a hop when its Location is a web
// address, alive when it is of another scheme, dead when there is none.
func redirected(address *url.URL, got exchange, said verdict) verdict {
	said.answer = Dead

	location := got.header.Get("Location")
	if location == "" {
		said.what += " with no Location"

		return said
	}

	next, err := address.Parse(location)
	if err != nil || next.Hostname() == "" && (next.Scheme == plain || next.Scheme == secure) {
		said.what += " with a Location that is no address"

		return said
	}

	if next.Scheme != plain && next.Scheme != secure {
		said.answer = Alive

		return said
	}

	next.Fragment, next.RawFragment = "", ""
	// net/url keeps the colon of a port that is not there.
	next.Host = strings.TrimSuffix(next.Host, ":")
	said.next = next

	return said
}

// attempt is an address asked once, through every redirect.
type attempt struct {
	answer Answer
	noName bool
	// cut says that the run ended before one of the requests was sent.
	cut   bool
	asked []Request
	// what and short are the last reply's, with the address that gave it
	// when a redirect led there.
	what, short string
}

func (a *asking) attempt(ctx context.Context, first *url.URL) attempt {
	tried := attempt{answer: Unanswered}
	address := first

	for hops := 0; ; hops++ {
		got, was := a.request(ctx, call{address: address, hop: hops > 0})
		if !was {
			tried.cut = true

			return tried
		}

		tried.asked = append(tried.asked, got.Request)

		said := sorted(address, got)
		tried.answer, tried.noName, tried.what, tried.short = said.answer, said.noName, said.what, said.short

		// An answer that came after a redirect names the address that gave it.
		if hops > 0 && !got.failed {
			tried.what += " from " + got.URL
			tried.short += " from " + got.URL
		}

		if said.next == nil {
			return tried
		}

		if hops == mostHops {
			tried.answer, tried.what = Dead, "more than ten redirects"

			return tried
		}

		address = said.next
	}
}

// found is what a run got for one address: the attempts it made, and what
// it did not do before it ended.
type found struct {
	attempts []attempt
	undone   string
	// said is the whole detail of an address that is unanswered for a
	// reason no attempt of its own gives.
	said string
}

// target asks an address, and a second time when it is unanswered. counted
// says that the address is one whose first attempt the run waits for.
func (a *asking) target(ctx context.Context, address string, counted bool) found {
	over := func() {
		if counted {
			a.names.firstOver()
		}
	}

	first, err := url.Parse(address)
	if err != nil {
		over()

		return found{attempts: []attempt{{answer: Dead, what: err.Error()}}}
	}

	one := a.attempt(ctx, first)

	over()

	switch {
	case len(one.asked) == 0:
		return found{undone: noRequest}
	case one.cut:
		return found{attempts: []attempt{one}, undone: noMoreRequest}
	case one.noName && a.names.gives(ctx), one.answer != Unanswered:
		return found{attempts: []attempt{one}}
	}

	if a.sleep(ctx, one.asked[0].At.Add(a.settings.Config.Again)) != nil {
		return found{attempts: []attempt{one}, undone: noSecondRequest}
	}

	two := a.attempt(ctx, first)

	switch {
	case len(two.asked) == 0:
		return found{attempts: []attempt{one}, undone: noSecondRequest}
	case two.cut:
		return found{attempts: []attempt{one, two}, undone: noMoreRequest}
	}

	return found{attempts: []attempt{one, two}}
}

// reply is the answer of an address. given is whether the resolver gave a
// name its address in the run, and over what ended a run that left the
// address without its answer.
func (f found) reply(given bool, over string) Reply {
	var reply Reply

	for _, tried := range f.attempts {
		reply.Asked = append(reply.Asked, tried.asked...)
	}

	if f.said != "" {
		reply.Answer, reply.Detail = Unanswered, f.said

		return reply
	}

	if f.undone == "" {
		last := f.attempts[len(f.attempts)-1]

		reply.Answer = last.answer
		if last.noName && given {
			reply.Answer = Dead
		}

		switch reply.Answer {
		case Alive:
			return reply
		case Dead, Refused:
			reply.Detail = last.what

			return reply
		case Unanswered:
		}
	}

	said := make([]string, 0, len(f.attempts)+1)

	for _, tried := range f.attempts {
		said = append(said, tried.short+" at "+tried.asked[len(tried.asked)-1].At.Format(time.TimeOnly))
	}

	if f.undone != "" {
		said = append(said, f.undone+" before "+over)
	}

	reply.Answer = Unanswered
	reply.Detail = strings.Join(said, ", ")

	return reply
}

// names is what a run knows of the resolver. A name it says does not exist
// is dead only in a run where it gave some name its address: on a machine
// with no network it may say so of every name.
type names struct {
	mu sync.Mutex
	// given is whether the resolver gave a name its address.
	given bool
	// firsts is the addresses whose first attempt is not over.
	firsts int
	// known is closed once given is true, or no first attempt is left that
	// could make it so.
	known  chan struct{}
	closed bool
}

// resolved is httptrace's DNSDone.
func (n *names) resolved(info httptrace.DNSDoneInfo) {
	if info.Err != nil || len(info.Addrs) == 0 {
		return
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	n.given = true
	n.settled()
}

func (n *names) firstOver() {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.firsts--
	if n.firsts == 0 {
		n.settled()
	}
}

func (n *names) settled() {
	if !n.closed {
		n.closed = true
		close(n.known)
	}
}

// gives waits for the resolver to give a name its address, or for the first
// attempt of every address to be over, and says which.
func (n *names) gives(ctx context.Context) bool {
	select {
	case <-n.known:
	case <-ctx.Done():
	}

	return n.gave()
}

func (n *names) gave() bool {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.given
}
