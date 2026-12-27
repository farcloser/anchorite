// The contract of `anchorite check` for the links to the web, from
// docs/design.md:
//
//   - ask: a web target gets a GET, and the reply is sorted by the first row
//     of the answers table it fits. Each row has a test named after it, but
//     "the host's name does not exist", which needs a resolver that says so:
//     its test is skipped on a machine that has none.
//   - A redirect is a hop: a request of its own, to the host it names, under
//     that host's pacing. After ten hops, dead.
//   - Hosts and pacing: a host is a scheme, a name and a port, with its
//     `interval` and its `parallel`, two when it has none; sixteen requests
//     are in flight at most. A rate limit is the host's: no request goes to
//     it before the time it gave, or for `again` when it gave none.
//   - Asking again: an unanswered target is asked a second time, once, from
//     its first address, no sooner than `again` after its first request. The
//     second reply is the answer. A refused target gets no second request.
//   - Patience: when it is spent the run sends no more requests, and says of
//     each link how far it got. A `Retry-After` that reaches past it is not
//     waited for.
//   - The request says who asks, and goes through a transport set for the
//     public web: http, TLS 1.2, any key the standard library verifies.
//   - The report: a line for each place a dead, a refused or an unanswered
//     link is written; the JSON report has each request, with the address it
//     went to. Without a base every link that is not alive is held.
//
// Hosts are local servers on 127.0.0.1, one port each: each is a host of its
// own to the pacing. Times are settings, set here in milliseconds, but
// `Retry-After`, which counts whole seconds.

package main_test

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
)

// quick is a configuration under which no test waits: an unanswered link is
// asked again at once.
const quick = "again = \"20ms\"\ntimeout = \"20s\"\n"

const whoAsks = "anchorite/dev (+https://github.com/farcloser/anchorite)"

// hit is one request a site got.
type hit struct {
	at                  time.Time
	method, path, agent string
}

// site is a local server, which notes each request it gets.
type site struct {
	*httptest.Server

	mu    sync.Mutex
	asked []hit
}

// noted returns a handler that notes each request, then answers it with the
// number of requests the site has had for that path, this one included.
func (s *site) noted(answer func(nth int, w http.ResponseWriter, r *http.Request)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.asked = append(s.asked, hit{at: time.Now(), method: r.Method, path: r.URL.Path, agent: r.UserAgent()})
		nth := 0

		for _, before := range s.asked {
			if before.path == r.URL.Path {
				nth++
			}
		}
		s.mu.Unlock()

		answer(nth, w, r)
	})
}

func (s *site) hits() []hit {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.asked)
}

// to returns the times of the requests the site got for a path.
func (s *site) to(path string) []time.Time {
	var times []time.Time

	for _, got := range s.hits() {
		if got.path == path {
			times = append(times, got.at)
		}
	}

	return times
}

// serve starts a site over http.
func serve(t *testing.T, answer func(nth int, w http.ResponseWriter, r *http.Request)) *site {
	t.Helper()

	made := &site{}
	made.Server = httptest.NewServer(made.noted(answer))
	t.Cleanup(made.Close)

	return made
}

// always answers every request with one status.
func always(code int) func(int, http.ResponseWriter, *http.Request) {
	return func(_ int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

// firstOnly answers the first request it gets, whatever its path, with a
// status and a Retry-After when it is given one, and every other with a 200.
func firstOnly(code int, after string) func(int, http.ResponseWriter, *http.Request) {
	var got atomic.Int32

	return func(_ int, w http.ResponseWriter, _ *http.Request) {
		if got.Add(1) > 1 {
			return
		}

		if after != "" {
			w.Header().Set("Retry-After", after)
		}

		w.WriteHeader(code)
	}
}

// silent never answers.
func silent(_ int, _ http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(time.Minute):
	}
}

// byPath answers a request with the status its path names: /404 with a 404.
func byPath(_ int, w http.ResponseWriter, r *http.Request) {
	code, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
	if err != nil {
		code = http.StatusTeapot
	}

	w.WriteHeader(code)
}

// unheard returns an address nothing listens at: a port that was just given
// back.
func unheard(t *testing.T) string {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	return "http://" + listener.Addr().String() + "/"
}

// linking makes a repository whose README.md writes each link on a line of
// its own, the first on line 1 and the next two lines down, with the
// configuration in anchorite.toml.
func linking(t *testing.T, settings string, links ...string) string {
	t.Helper()

	var readme strings.Builder

	for _, link := range links {
		fmt.Fprintf(&readme, "<%s>\n\n", link)
	}

	return repository(t, map[string]string{"README.md": readme.String(), "anchorite.toml": settings})
}

// started is a run of the command that has not ended.
type started struct {
	command     *exec.Cmd
	stdout, err *strings.Builder
}

// start runs `anchorite check` under the tree's configuration, and returns
// without waiting for it.
func start(t *testing.T, dir string, env []string, arguments ...string) *started {
	t.Helper()

	run := &started{stdout: &strings.Builder{}, err: &strings.Builder{}}
	run.command = exec.CommandContext(t.Context(), built,
		append([]string{"check", "-config", "anchorite.toml"}, arguments...)...)
	run.command.Dir = dir

	run.command.Env = append(environment(), env...)
	run.command.Stdout = run.stdout
	run.command.Stderr = run.err

	if err := run.command.Start(); err != nil {
		t.Fatal(err)
	}

	return run
}

// ended waits for the run, and returns its status, its report, and what it
// wrote on standard error.
func (s *started) ended(t *testing.T) (code int, report, stderr string) {
	t.Helper()

	var exit *exec.ExitError
	if err := s.command.Wait(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}

	return s.command.ProcessState.ExitCode(), s.stdout.String(), s.err.String()
}

// timeless is a report with every time of day replaced by HH:MM:SS.
func timeless(report string) string {
	return regexp.MustCompile(`\b\d\d:\d\d:\d\d\b`).ReplaceAllString(report, "HH:MM:SS")
}

// asked runs `anchorite check` under the tree's configuration, and returns
// its status and its report without its times, which it must give with
// nothing on standard error.
func asked(t *testing.T, dir string, arguments ...string) (code int, report string) {
	t.Helper()

	return askedWith(t, dir, nil, arguments...)
}

// askedWith is asked, with more in the run's environment.
func askedWith(t *testing.T, dir string, env []string, arguments ...string) (code int, report string) {
	t.Helper()

	code, report, stderr := start(t, dir, env, arguments...).ended(t)
	if stderr != "" {
		t.Fatalf("status %d, standard error %q, report:\n%s", code, stderr, report)
	}

	return code, timeless(report)
}

// counted is the two lines that end a report.
func counted(links, distinct, alive, dead, refused, unanswered int) string {
	written := fmt.Sprintf("%d links", links)
	if links == 1 {
		written = "1 link"
	}

	return fmt.Sprintf(
		"%s in 1 file, %d distinct: %d alive, %d dead, %d refused, %d unanswered, 0 excluded, 0 not asked\n"+
			"%d held, 0 let through\n",
		written, distinct, alive, dead, refused, unanswered, dead+refused+unanswered,
	)
}

// sentRequest is one request of the JSON report, and reported one link.
type sentRequest struct {
	At     time.Time `json:"at"`
	URL    string    `json:"url"`
	Status int       `json:"status"`
	Detail string    `json:"detail"`
}

type reported struct {
	Link    string        `json:"link"`
	Answer  string        `json:"answer"`
	Unasked string        `json:"unasked"`
	Detail  string        `json:"detail"`
	Outcome string        `json:"outcome"`
	Asked   []sentRequest `json:"asked"`
}

// program runs `anchorite check -format json` and returns its status and
// the links of its report, by link.
func program(t *testing.T, dir string, env []string, arguments ...string) (code int, links map[string]reported) {
	t.Helper()

	code, report, stderr := start(t, dir, env, append([]string{"-format", "json"}, arguments...)...).ended(t)
	if stderr != "" {
		t.Fatalf("status %d, standard error %q, report:\n%s", code, stderr, report)
	}

	var document struct {
		Links []reported `json:"links"`
	}

	if err := json.Unmarshal([]byte(report), &document); err != nil {
		t.Fatalf("%v in:\n%s", err, report)
	}

	links = map[string]reported{}
	for _, one := range document.Links {
		links[one.Link] = one
	}

	return code, links
}

// A 2xx is alive. The request is a GET that says who asks, and equal links
// are asked once.
func TestA2xxIsAlive(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/200", host.URL+"/200#part", host.URL+"/204", host.URL+"/299")

	code, report := asked(t, dir)

	same(t, report, counted(4, 3, 3, 0, 0, 0))

	if code != 0 {
		t.Fatalf("status %d", code)
	}

	hits := host.hits()
	slices.SortFunc(hits, func(a, b hit) int { return strings.Compare(a.path, b.path) })

	for position, path := range []string{"/200", "/204", "/299"} {
		if len(hits) != 3 || hits[position].path != path || hits[position].method != http.MethodGet ||
			hits[position].agent != whoAsks {
			t.Fatalf("the host was asked %+v", hits)
		}
	}
}

// A page is asked for as a browser asks for it: a host that has a page for
// the one who accepts HTML, and none for anyone else, has it for a run.
func TestAPageIsAskedForAsABrowserAsks(t *testing.T) {
	t.Parallel()

	const accepted = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

	host := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != accepted {
			w.WriteHeader(http.StatusNotFound)
		}
	})
	dir := linking(t, quick, host.URL+"/page")

	code, report := asked(t, dir)

	same(t, report, counted(1, 1, 1, 0, 0, 0))

	if code != 0 {
		t.Fatalf("status %d", code)
	}
}

// A 3xx with a Location that is a web target is a hop, to the host it names:
// the answer is the last hop's, and names the address that gave it.
func TestARedirectIsAHopToTheHostItNames(t *testing.T) {
	t.Parallel()

	last := serve(t, byPath)
	first := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gone":
			http.Redirect(w, r, last.URL+"/404#top", http.StatusMovedPermanently)
		case "/a/there":
			// A Location is read from the address that sent it.
			w.Header().Set("Location", "../200")
			w.WriteHeader(http.StatusSeeOther)
		default:
			byPath(0, w, r)
		}
	})

	dir := linking(t, quick, first.URL+"/gone", first.URL+"/a/there")

	code, report := asked(t, dir)

	same(t, report, "README.md:1: "+first.URL+"/gone: dead: 404 Not Found from "+last.URL+"/404\n\n"+
		counted(2, 2, 1, 1, 0, 0))

	if code != 1 {
		t.Fatalf("status %d", code)
	}

	if len(first.to("/200")) != 1 || len(last.to("/404")) != 1 {
		t.Fatalf("asked %+v and %+v", first.hits(), last.hits())
	}
}

// A hop that has no reply names the address that was asked, as a reply
// does.
func TestAHopWithNoReplyNamesItsAddress(t *testing.T) {
	t.Parallel()

	closed := unheard(t)
	first := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, closed, http.StatusFound)
	})

	code, links := program(t, linking(t, quick, first.URL+"/"), nil)

	got := links[first.URL+"/"]
	if code != 1 || got.Answer != "unanswered" || len(got.Asked) != 4 ||
		!strings.HasPrefix(got.Asked[1].Detail, "no connection: ") ||
		!strings.HasSuffix(got.Asked[1].Detail, " (asking "+closed+")") || got.Asked[1].URL != closed {
		t.Fatalf("status %d, %+v", code, got)
	}
}

// After ten hops, dead.
func TestTenHopsAreFollowedAndOneMoreIsDead(t *testing.T) {
	t.Parallel()

	// /3 sends to /2, and so on down to /0, which is there.
	host := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		left, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		if left == 0 {
			return
		}

		http.Redirect(w, r, "/"+strconv.Itoa(left-1), http.StatusFound)
	})

	dir := linking(t, quick, host.URL+"/10", host.URL+"/11")

	code, report := asked(t, dir)

	same(t, report, "README.md:3: "+host.URL+"/11: dead: more than ten redirects\n\n"+counted(2, 2, 1, 1, 0, 0))

	if code != 1 {
		t.Fatalf("status %d", code)
	}
}

// A 3xx with a Location of another scheme is alive: the host sent the reader
// on, to a place a run does not ask.
func TestARedirectToAnotherSchemeIsAlive(t *testing.T) {
	t.Parallel()

	host := serve(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "mailto:someone@farcloser.world")
		w.WriteHeader(http.StatusFound)
	})

	code, report := asked(t, linking(t, quick, host.URL+"/write"))

	same(t, report, counted(1, 1, 1, 0, 0, 0))

	if code != 0 {
		t.Fatalf("status %d", code)
	}
}

// A 429, and a 403 or a 503 that carries Retry-After, are unanswered and a
// rate limit: the host gets no request before the time it gave, the links
// that waited for it have not used their first request, and the link that
// met the limit is asked again.
func TestARateLimitPausesItsHost(t *testing.T) {
	t.Parallel()

	for _, limit := range []int{http.StatusTooManyRequests, http.StatusForbidden, http.StatusServiceUnavailable} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			t.Parallel()

			host := serve(t, firstOnly(limit, "1"))

			// One request at once: the second link waits for the first.
			dir := linking(t, quick+"[host.\"127.0.0.1\"]\nparallel = 1\n", host.URL+"/a", host.URL+"/b")

			code, report := asked(t, dir)

			same(t, report, counted(2, 2, 2, 0, 0, 0))

			if code != 0 {
				t.Fatalf("status %d", code)
			}

			hits := host.hits()
			if len(hits) != 3 || hits[1].at.Sub(hits[0].at) < time.Second {
				t.Fatalf("the host was asked %+v", hits)
			}
		})
	}
}

// Only a rate limit pauses a host: after any other reply the next request
// to the host goes at once, however long `again` is.
func TestOnlyARateLimitPausesItsHost(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	settings := "again = \"1m\"\n[host.\"127.0.0.1\"]\nparallel = 1\n"
	dir := linking(t, settings,
		host.URL+"/200", host.URL+"/404", host.URL+"/401", host.URL+"/403", host.URL+"/204")

	code, report := asked(t, dir, "-patience", "10s")

	same(t, report, "README.md:3: "+host.URL+"/404: dead: 404 Not Found\n"+
		"README.md:5: "+host.URL+"/401: refused: 401 Unauthorized\n"+
		"README.md:7: "+host.URL+"/403: refused: 403 Forbidden\n\n"+counted(5, 5, 2, 1, 2, 0))

	if code != 1 {
		t.Fatalf("status %d", code)
	}
}

// A rate limit with no time is for `again`.
func TestARateLimitWithNoTimeIsForAgain(t *testing.T) {
	t.Parallel()

	host := serve(t, firstOnly(http.StatusTooManyRequests, ""))

	const again = 400 * time.Millisecond

	dir := linking(t, "again = \"400ms\"\n[host.\"127.0.0.1\"]\nparallel = 1\n", host.URL+"/a", host.URL+"/b")

	code, report := asked(t, dir)

	same(t, report, counted(2, 2, 2, 0, 0, 0))

	hits := host.hits()
	if code != 0 || len(hits) != 3 || hits[1].at.Sub(hits[0].at) < again {
		t.Fatalf("status %d, and the host was asked %+v", code, hits)
	}
}

// A rate limit pauses the host that sent it, whichever link led there, and a
// link is asked again from its first address.
func TestARateLimitPausesTheHostThatSentIt(t *testing.T) {
	t.Parallel()

	limited := serve(t, firstOnly(http.StatusTooManyRequests, "1"))
	first := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, limited.URL+r.URL.Path, http.StatusFound)
	})

	settings := quick + "[host.\"" + strings.TrimPrefix(limited.URL, "http://") + "\"]\nparallel = 1\n"
	dir := linking(t, settings, first.URL+"/a", first.URL+"/b")

	code, report := asked(t, dir)

	same(t, report, counted(2, 2, 2, 0, 0, 0))

	hits := limited.hits()
	if code != 0 || len(hits) != 3 || hits[1].at.Sub(hits[0].at) < time.Second || len(first.hits()) != 3 {
		t.Fatalf("status %d, the host that limits was asked %+v, and the first %+v", code, hits, first.hits())
	}
}

// A 401 and a 403 are refused, and get no second request.
func TestA401AndA403AreRefused(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/401", host.URL+"/403")

	code, report := asked(t, dir)

	same(t, report, "README.md:1: "+host.URL+"/401: refused: 401 Unauthorized\n"+
		"README.md:3: "+host.URL+"/403: refused: 403 Forbidden\n\n"+
		counted(2, 2, 0, 0, 2, 0))

	if code != 1 || len(host.hits()) != 2 {
		t.Fatalf("status %d, and the host was asked %+v", code, host.hits())
	}
}

// A 408 and a 5xx are unanswered, and asked a second time, once, no sooner
// than `again` after the first.
func TestA408AndA5xxAreUnansweredAndAskedAgain(t *testing.T) {
	t.Parallel()

	host := serve(t, byPath)
	dir := linking(t, quick, host.URL+"/408", host.URL+"/500", host.URL+"/503", host.URL+"/599")

	code, report := asked(t, dir)

	same(t, report, "README.md:1: "+host.URL+"/408: unanswered: 408 at HH:MM:SS, 408 at HH:MM:SS\n"+
		"README.md:3: "+host.URL+"/500: unanswered: 500 at HH:MM:SS, 500 at HH:MM:SS\n"+
		"README.md:5: "+host.URL+"/503: unanswered: 503 at HH:MM:SS, 503 at HH:MM:SS\n"+
		"README.md:7: "+host.URL+"/599: unanswered: 599 at HH:MM:SS, 599 at HH:MM:SS\n\n"+
		counted(4, 4, 0, 0, 0, 4))

	if code != 1 {
		t.Fatalf("status %d", code)
	}

	for _, path := range []string{"/408", "/500", "/503", "/599"} {
		if times := host.to(path); len(times) != 2 {
			t.Fatalf("%s was asked at %v", path, times)
		}
	}
}

// The second request is made no sooner than `again` after the first.
func TestTheSecondRequestWaitsForAgain(t *testing.T) {
	t.Parallel()

	const again = 2 * time.Second

	host := serve(t, byPath)
	link := host.URL + "/503"

	code, links := program(t, linking(t, "again = \""+again.String()+"\"\n", link), nil)

	got, times := links[link], host.to("/503")
	if code != 1 || len(got.Asked) != 2 || len(times) != 2 {
		t.Fatalf("status %d, reported %+v, asked at %v", code, got, times)
	}

	// The host sees a request later than it left, by a time that nothing
	// bounds: only the run says when the first left. It says so to the
	// second, which is why `again` is two.
	if left := got.Asked[0].At; times[1].Before(left.Add(again)) {
		t.Fatalf("the first request left at %s, and the second came at %s", left, times[1])
	}
}

// The second reply is the answer, whatever it is.
func TestTheSecondReplyIsTheAnswer(t *testing.T) {
	t.Parallel()

	host := serve(t, func(nth int, w http.ResponseWriter, r *http.Request) {
		if nth == 1 {
			w.WriteHeader(http.StatusBadGateway)

			return
		}

		byPath(nth, w, r)
	})

	dir := linking(t, quick, host.URL+"/200", host.URL+"/404", host.URL+"/403")

	code, report := asked(t, dir)

	same(t, report, "README.md:3: "+host.URL+"/404: dead: 404 Not Found\n"+
		"README.md:5: "+host.URL+"/403: refused: 403 Forbidden\n\n"+
		counted(3, 3, 1, 1, 1, 0))

	if code != 1 || len(host.hits()) != 6 {
		t.Fatalf("status %d, and the host was asked %+v", code, host.hits())
	}
}

// Any other status is dead: a 404, a 410, the rest of the 4xx, a 3xx with no
// Location. A dead link gets no second request.
func TestAnyOtherStatusIsDead(t *testing.T) {
	t.Parallel()

	host := serve(t, func(nth int, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/nowhere" {
			w.Header().Set("Location", "http://")
			w.WriteHeader(http.StatusFound)

			return
		}

		byPath(nth, w, r)
	})

	dir := linking(t, quick, host.URL+"/404", host.URL+"/410", host.URL+"/400", host.URL+"/418",
		host.URL+"/302", host.URL+"/304", host.URL+"/nowhere", host.URL+"/600", host.URL+"/300", host.URL+"/399")

	code, report := asked(t, dir)

	same(t, report, "README.md:1: "+host.URL+"/404: dead: 404 Not Found\n"+
		"README.md:3: "+host.URL+"/410: dead: 410 Gone\n"+
		"README.md:5: "+host.URL+"/400: dead: 400 Bad Request\n"+
		"README.md:7: "+host.URL+"/418: dead: 418 I'm a teapot\n"+
		"README.md:9: "+host.URL+"/302: dead: 302 Found with no Location\n"+
		"README.md:11: "+host.URL+"/304: dead: 304 Not Modified with no Location\n"+
		"README.md:13: "+host.URL+"/nowhere: dead: 302 Found with a Location that is no address\n"+
		"README.md:15: "+host.URL+"/600: dead: 600\n"+
		"README.md:17: "+host.URL+"/300: dead: 300 Multiple Choices with no Location\n"+
		"README.md:19: "+host.URL+"/399: dead: 399 with no Location\n\n"+
		counted(10, 10, 0, 10, 0, 0))

	if code != 1 || len(host.hits()) != 10 {
		t.Fatalf("status %d, and the host was asked %+v", code, host.hits())
	}
}

// No connection, a connection that was cut, a TLS handshake that did not
// complete and no reply within `timeout` are unanswered, and asked again.
func TestNoReplyIsUnanswered(t *testing.T) {
	t.Parallel()

	closed := unheard(t)
	cut := serve(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		connection, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = connection.Close()
		}
	})
	quiet := serve(t, silent)
	// A certificate the run was not told to trust.
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(untrusted.Close)

	unanswered := func(links map[string]reported, reasons map[string]string) {
		t.Helper()

		for address, why := range reasons {
			got := links[address]
			if got.Answer != "unanswered" || got.Outcome != "held" || len(got.Asked) != 2 {
				t.Fatalf("%s: %+v", address, got)
			}

			for _, one := range got.Asked {
				if one.Status != 0 || !strings.HasPrefix(one.Detail, why) || one.URL != address {
					t.Errorf("%s: %+v", address, one)
				}
			}
		}
	}

	// Only the host that says nothing is to run into `timeout`. The others
	// are asked in a run of their own, with one that a slow machine does not
	// reach: a handshake has taken more than 400ms.
	code, links := program(t, linking(t, quick, closed, cut.URL+"/", untrusted.URL+"/"), nil)
	if code != 1 || len(links) != 3 {
		t.Fatalf("status %d, links %+v", code, links)
	}

	unanswered(links, map[string]string{
		closed:              "no connection: ",
		cut.URL + "/":       "no reply: ",
		untrusted.URL + "/": "the TLS handshake did not complete: ",
	})

	code, links = program(t, linking(t, "again = \"20ms\"\ntimeout = \"400ms\"\n", quiet.URL+"/"), nil)
	if code != 1 || len(links) != 1 {
		t.Fatalf("status %d, links %+v", code, links)
	}

	unanswered(links, map[string]string{quiet.URL + "/": "no reply within 400ms"})

	late := links[quiet.URL+"/"]
	same(t, late.Detail, "no reply within 400ms at "+late.Asked[0].At.Format(time.TimeOnly)+
		", no reply within 400ms at "+late.Asked[1].At.Format(time.TimeOnly))
}

// The transport is set for the public web: a page a browser opens is alive,
// over TLS 1.2 and with an RSA key as over TLS 1.3. The certificate is the
// test's own, named to the run in SSL_CERT_FILE.
func TestHTTPSIsAskedAsABrowserWould(t *testing.T) {
	t.Parallel()

	current := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(current.Close)

	older := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	older.TLS = &tls.Config{MaxVersion: tls.VersionTLS12}
	older.StartTLS()
	t.Cleanup(older.Close)

	dir := linking(t, quick, current.URL+"/", older.URL+"/")
	trusted := filepath.Join(dir, "trusted.pem")
	encoded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: current.Certificate().Raw})

	if err := os.WriteFile(trusted, encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	code, links := program(t, dir, []string{"SSL_CERT_FILE=" + trusted})
	if code != 0 || links[current.URL+"/"].Answer != "alive" || links[older.URL+"/"].Answer != "alive" {
		t.Fatalf("status %d, links %+v", code, links)
	}
}

// framed writes one frame of HTTP/2.
func framed(to io.Writer, kind, flags byte, stream []byte, payload ...byte) {
	size := len(payload)
	_, _ = to.Write(
		append(append([]byte{byte(size >> 16), byte(size >> 8), byte(size), kind, flags}, stream...), payload...),
	)
}

// Standard error is for what anchorite has to say about itself. A host that
// sends a frame of a type HTTP/2 does not have is told of by Go's transport,
// through the standard logger: the run says nothing of it, and the link has
// its answer.
func TestAFrameOfNoTypeIsNotSaid(t *testing.T) {
	t.Parallel()

	const (
		headers, settings, noType   = 0x1, 0x4, 0xfa
		ack, endStream, endHeaders  = 0x1, 0x1, 0x4
		preface, head, toStream, ok = 24, 9, 5, 0x88
	)

	host := httptest.NewUnstartedServer(nil)
	host.TLS = &tls.Config{NextProtos: []string{"h2"}}
	// The connection is spoken here, frame by frame: a 200 with no body to
	// each request, after a frame of no type on its stream.
	host.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
		"h2": func(_ *http.Server, conn *tls.Conn, _ http.Handler) {
			from := bufio.NewReader(conn)
			if _, err := from.Discard(preface); err != nil {
				return
			}

			framed(conn, settings, 0, make([]byte, head-toStream))

			for {
				got := make([]byte, head)
				if _, err := io.ReadFull(from, got); err != nil {
					return
				}

				if _, err := from.Discard(int(got[0])<<16 | int(got[1])<<8 | int(got[2])); err != nil {
					return
				}

				switch {
				case got[3] == settings && got[4]&ack == 0:
					framed(conn, settings, ack, got[toStream:])
				case got[3] == headers:
					framed(conn, noType, 0, got[toStream:], '?')
					framed(conn, headers, endStream|endHeaders, got[toStream:], ok)
				}
			}
		},
	}
	host.StartTLS()
	t.Cleanup(host.Close)

	dir := linking(t, quick, host.URL+"/")
	trusted := filepath.Join(dir, "trusted.pem")
	encoded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: host.Certificate().Raw})

	if err := os.WriteFile(trusted, encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	// program fails on a word on standard error.
	code, links := program(t, dir, []string{"SSL_CERT_FILE=" + trusted})
	if code != 0 || links[host.URL+"/"].Answer != "alive" {
		t.Fatalf("status %d, links %+v", code, links)
	}
}

// What a host sends reaches the text report as text: a control character in
// the detail of an answer is written as its code, as one in a link is. The
// names of a certificate are the host's to choose, and Go's verifier says
// them as they are.
func TestAControlCharacterAHostSendsIsWrittenAsItsCode(t *testing.T) {
	t.Parallel()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	names := []string{"a.invalid\nforged.md:1: https://forged.invalid/: dead: 404 Not Found", "b.invalid\x1b[31mRED"}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "the test's"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: names,
	}

	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	host := httptest.NewUnstartedServer(http.NotFoundHandler())
	host.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}},
	}
	host.StartTLS()
	t.Cleanup(host.Close)

	// A name the certificate does not hold: the names it holds are what the refusal quotes.
	link := "https://localhost:" + host.URL[strings.LastIndex(host.URL, ":")+1:] + "/"

	dir := linking(t, quick, link)
	trusted := filepath.Join(dir, "trusted.pem")

	if err := os.WriteFile(
		trusted,
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	code, report := askedWith(t, dir, []string{"SSL_CERT_FILE=" + trusted})
	if code != 1 {
		t.Fatalf("status %d, report:\n%s", code, report)
	}

	lines := strings.Split(report, "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[0], "README.md:1: "+link+": unanswered: ") ||
		!strings.Contains(
			lines[0],
			`a.invalid\x0aforged.md:1:`,
		) || !strings.Contains(lines[0], `b.invalid\x1b[31mRED`) {
		t.Fatalf("report:\n%q", report)
	}

	for _, char := range report {
		if char != '\n' && unicode.IsControl(char) {
			t.Fatalf("report:\n%q", report)
		}
	}
}

// crowd holds each request it gets until it has `full` of them at once, and
// for a moment more, and notes the most it had.
type crowd struct {
	full int

	mu        sync.Mutex
	now, most int
	reached   chan struct{}
	once      sync.Once
}

func crowded(full int) *crowd {
	return &crowd{full: full, reached: make(chan struct{})}
}

func (c *crowd) ServeHTTP(http.ResponseWriter, *http.Request) {
	c.mu.Lock()
	c.now++
	c.most = max(c.most, c.now)

	if c.now == c.full {
		c.once.Do(func() { close(c.reached) })
	}
	c.mu.Unlock()

	select {
	case <-c.reached:
		// One request too many would come now.
		time.Sleep(300 * time.Millisecond)
	case <-time.After(10 * time.Second):
	}

	c.mu.Lock()
	c.now--
	c.mu.Unlock()
}

func (c *crowd) had() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.most
}

// A host gets two requests at once when it has no `parallel` of its own.
func TestAHostGetsTwoRequestsAtOnce(t *testing.T) {
	t.Parallel()

	together := crowded(2)
	host := httptest.NewServer(together)
	t.Cleanup(host.Close)

	dir := linking(t, quick, host.URL+"/a", host.URL+"/b", host.URL+"/c", host.URL+"/d", host.URL+"/e")

	code, report := asked(t, dir)

	same(t, report, counted(5, 5, 5, 0, 0, 0))

	if code != 0 || together.had() != 2 {
		t.Fatalf("status %d, %d requests at once", code, together.had())
	}
}

// `host.<name>.parallel` is the most requests to that host at once. A name
// alone sets every port of that name, each still paced on its own, and a
// name with a port wins over the name alone.
func TestParallelIsTheHostsOwn(t *testing.T) {
	t.Parallel()

	alone, other, three, meet := crowded(1), crowded(1), crowded(3), crowded(2)
	// The two hosts of the name alone are asked /meet at once: each waits
	// for the other.
	both := func(own *crowd) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/meet" {
				meet.ServeHTTP(w, r)

				return
			}

			own.ServeHTTP(w, r)
		})
	}

	var hosts [3]*httptest.Server

	for position, handler := range []http.Handler{both(alone), both(other), three} {
		hosts[position] = httptest.NewServer(handler)
		t.Cleanup(hosts[position].Close)
	}

	settings := quick + "[host.\"127.0.0.1\"]\nparallel = 1\n" +
		"[host.\"" + strings.TrimPrefix(hosts[2].URL, "http://") + "\"]\nparallel = 3\n"

	var links []string

	for _, host := range hosts {
		for _, path := range []string{"/a", "/b", "/c", "/d"} {
			links = append(links, host.URL+path)
		}
	}

	first := linking(t, settings, links...)
	second := linking(t, settings, hosts[0].URL+"/meet", hosts[1].URL+"/meet")

	if code, report := asked(t, first); code != 0 || report != counted(12, 12, 12, 0, 0, 0) {
		t.Fatalf("status %d, report:\n%s", code, report)
	}

	if alone.had() != 1 || other.had() != 1 || three.had() != 3 {
		t.Fatalf("%d, %d and %d requests at once", alone.had(), other.had(), three.had())
	}

	if code, report := asked(t, second); code != 0 || report != counted(2, 2, 2, 0, 0, 0) || meet.had() != 2 {
		t.Fatalf("status %d, %d requests at once, report:\n%s", code, meet.had(), report)
	}
}

// `host.<name>.interval` is the least time between two requests to that
// host, as they leave: whatever a request waited for before, the host's rate
// limit or one of the run's places.
func TestIntervalIsTheLeastTimeBetweenTwoRequests(t *testing.T) {
	t.Parallel()

	const (
		interval = 400 * time.Millisecond
		// On the way one request may gain on the other, by far less than
		// this.
		least = 300 * time.Millisecond
	)

	apart := func(t *testing.T, hits []hit, from int) {
		t.Helper()

		for position := from + 1; position < len(hits); position++ {
			if hits[position].at.Sub(hits[position-1].at) < least {
				t.Fatalf("the host was asked %+v", hits)
			}
		}
	}

	settings := quick + "[host.\"127.0.0.1\"]\ninterval = \"" + interval.String() + "\"\n"

	t.Run("of a host with nothing to wait for", func(t *testing.T) {
		t.Parallel()

		host := serve(t, always(http.StatusOK))
		dir := linking(t, settings, host.URL+"/a", host.URL+"/b", host.URL+"/c", host.URL+"/d")

		code, report := asked(t, dir)

		same(t, report, counted(4, 4, 4, 0, 0, 0))

		hits := host.hits()
		if code != 0 || len(hits) != 4 {
			t.Fatalf("status %d, and the host was asked %+v", code, hits)
		}

		apart(t, hits, 0)
	})

	// The requests that waited for the rate limit to end do not leave
	// together when it does.
	t.Run("after a rate limit", func(t *testing.T) {
		t.Parallel()

		host := serve(t, firstOnly(http.StatusTooManyRequests, "1"))
		dir := linking(t, settings, host.URL+"/a", host.URL+"/b", host.URL+"/c")

		code, report := asked(t, dir)

		same(t, report, counted(3, 3, 3, 0, 0, 0))

		hits := host.hits()
		if code != 0 || len(hits) != 4 || hits[1].at.Sub(hits[0].at) < time.Second-50*time.Millisecond {
			t.Fatalf("status %d, and the host was asked %+v", code, hits)
		}

		apart(t, hits, 1)
	})

	// Nor do the requests that waited for one of the run's places, which
	// twenty-four other hosts hold for a second.
	t.Run("after the wait for a place", func(t *testing.T) {
		t.Parallel()

		host := serve(t, always(http.StatusOK))
		links := []string{host.URL + "/a", host.URL + "/b", host.URL + "/c"}

		for range 24 {
			other := serve(t, func(_ int, _ http.ResponseWriter, _ *http.Request) { time.Sleep(time.Second) })
			links = append(links, other.URL+"/")
		}

		code, report := asked(t, linking(t, settings, links...))

		same(t, report, counted(27, 27, 27, 0, 0, 0))

		hits := host.hits()
		if code != 0 || len(hits) != 3 {
			t.Fatalf("status %d, and the host was asked %+v", code, hits)
		}

		apart(t, hits, 0)
	})
}

// Sixteen requests are in flight at most, across all hosts.
func TestSixteenRequestsAreInFlightAtMost(t *testing.T) {
	t.Parallel()

	together := crowded(16)

	var links []string

	for range 20 {
		host := httptest.NewServer(together)
		t.Cleanup(host.Close)

		links = append(links, host.URL+"/")
	}

	code, report := asked(t, linking(t, quick, links...))

	same(t, report, counted(20, 20, 20, 0, 0, 0))

	if code != 0 || together.had() != 16 {
		t.Fatalf("status %d, %d requests at once", code, together.had())
	}
}

// When the patience is spent the run sends no more requests, and the report
// says of each link how far it got.
func TestThePatienceEndsTheRun(t *testing.T) {
	t.Parallel()

	host := serve(t, always(http.StatusBadGateway))
	// The second request to the host would leave after ten minutes: it is
	// not waited for, and the run ends long before its patience does.
	dir := linking(t, quick+"[host.\"127.0.0.1\"]\ninterval = \"10m\"\n", host.URL+"/a", host.URL+"/b")

	began := time.Now()
	code, links := program(t, dir, nil, "-patience", "30s")

	details := []string{links[host.URL+"/a"].Detail, links[host.URL+"/b"].Detail}
	slices.Sort(details)

	same(t, timeless(strings.Join(details, "\n")),
		"502 at HH:MM:SS, no second request before the patience was spent\n"+
			"no request before the patience was spent")

	if code != 1 || len(host.hits()) != 1 || time.Since(began) > 8*time.Second {
		t.Fatalf("status %d after %s, and the host was asked %+v", code, time.Since(began), host.hits())
	}

	for _, got := range links {
		if got.Answer != "unanswered" || got.Outcome != "held" {
			t.Fatalf("%+v", got)
		}
	}
}

// A request the patience ends has no reply, and a Retry-After that reaches
// past the patience is not waited for.
func TestThePatienceIsNotOutlasted(t *testing.T) {
	t.Parallel()

	quiet := serve(t, silent)
	limited := serve(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	})

	began := time.Now()
	code, report := asked(t, linking(t, quick, limited.URL+"/"), "-patience", "1m")

	same(t, report, "README.md:1: "+limited.URL+
		"/: unanswered: 429 at HH:MM:SS, no second request before the patience was spent\n\n"+counted(1, 1, 0, 0, 0, 1))

	if code != 1 || time.Since(began) > 30*time.Second {
		t.Fatalf("status %d after %s", code, time.Since(began))
	}

	code, links := program(t, linking(t, quick, quiet.URL+"/"), nil, "-patience", "500ms")

	got := links[quiet.URL+"/"]
	within := regexp.MustCompile(
		`^no reply within \d+ms at \d\d:\d\d:\d\d, no second request before the patience was spent$`,
	)

	if code != 1 || got.Answer != "unanswered" || len(got.Asked) != 1 || !within.MatchString(got.Detail) {
		t.Fatalf("status %d, %+v", code, got)
	}
}

// U10: a program reads each request, a redirect's included, with the address
// it went to.
func TestCheckOnTheWebForAProgram(t *testing.T) {
	t.Parallel()

	host := serve(t, func(nth int, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/503", http.StatusPermanentRedirect)

			return
		}

		byPath(nth, w, r)
	})

	dir := linking(t, quick, host.URL+"/200", host.URL+"/moved")

	began := time.Now().Add(-time.Second)
	code, links := program(t, dir, nil)

	alive, unanswered := links[host.URL+"/200"], links[host.URL+"/moved"]
	if code != 1 || len(links) != 2 || alive.Answer != "alive" || alive.Outcome != "" || alive.Detail != "" ||
		len(alive.Asked) != 1 || alive.Asked[0].Status != http.StatusOK || alive.Asked[0].Detail != "OK" {
		t.Fatalf("status %d, links %+v", code, links)
	}

	want := []sentRequest{
		{URL: host.URL + "/moved", Status: http.StatusPermanentRedirect, Detail: "Permanent Redirect"},
		{URL: host.URL + "/503", Status: http.StatusServiceUnavailable, Detail: "Service Unavailable"},
		{URL: host.URL + "/moved", Status: http.StatusPermanentRedirect, Detail: "Permanent Redirect"},
		{URL: host.URL + "/503", Status: http.StatusServiceUnavailable, Detail: "Service Unavailable"},
	}

	if unanswered.Answer != "unanswered" || unanswered.Outcome != "held" || len(unanswered.Asked) != len(want) {
		t.Fatalf("%+v", unanswered)
	}

	for position, one := range unanswered.Asked {
		at := one.At
		if one.At.Location() != time.UTC || at.Before(began) || at.After(time.Now().Add(time.Second)) {
			t.Errorf("request %d was made at %s", position, one.At)
		}

		one.At = time.Time{}
		if one != want[position] {
			t.Errorf("request %d: %+v", position, one)
		}
	}

	same(t, unanswered.Detail, "503 from "+host.URL+"/503 at "+unanswered.Asked[1].At.Format(time.TimeOnly)+
		", 503 from "+host.URL+"/503 at "+unanswered.Asked[3].At.Format(time.TimeOnly))
}

// With -offline no host is asked.
func TestOfflineAsksNoHost(t *testing.T) {
	t.Parallel()

	host := serve(t, always(http.StatusNotFound))

	code, report := asked(t, linking(t, quick, host.URL+"/a"), "-offline")

	same(
		t,
		report,
		"1 link in 1 file, 1 distinct: 0 alive, 0 dead, 0 refused, 0 unanswered, 0 excluded, 0 not asked, 1 skipped\n"+
			"0 held, 0 let through\n",
	)

	if code != 0 || len(host.hits()) != 0 {
		t.Fatalf("status %d, and the host was asked %+v", code, host.hits())
	}
}

// An excluded link is not asked.
func TestAnExcludedLinkIsNotAsked(t *testing.T) {
	t.Parallel()

	host := serve(t, always(http.StatusNotFound))
	dir := linking(t, quick+"exclude = ['/login$']\n", host.URL+"/login")

	code, report := asked(t, dir)

	same(t, report, "1 link in 1 file, 1 distinct: 0 alive, 0 dead, 0 refused, 0 unanswered, 1 excluded, 0 not asked\n"+
		"0 held, 0 let through\n")

	if code != 0 || len(host.hits()) != 0 {
		t.Fatalf("status %d, and the host was asked %+v", code, host.hits())
	}
}

// Of two rate limits of a host, the one that ends last holds.
// A rate limit that comes while a request waits for one of the run's places
// holds that request too.
func TestARateLimitHoldsARequestThatWaitedForAPlace(t *testing.T) {
	t.Parallel()

	const (
		// All the places of a run but one, which the request that is told to
		// wait has.
		holders = 15
		// For a request to get from one wait to the next.
		settle = 300 * time.Millisecond
	)

	var (
		got, held                  atomic.Int32
		first, almost, full, limit = make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
		told                       = make(chan time.Time, 1)
	)

	wait := func(signal chan struct{}) {
		select {
		case <-signal:
		case <-time.After(20 * time.Second):
		}
	}

	// The first request is told to wait once every place is held: its own,
	// and the others by requests whose replies do not come.
	limited := serve(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		if got.Add(1) > 1 {
			return
		}

		close(first)
		wait(full)
		time.Sleep(settle)

		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)

		told <- time.Now()

		close(limit)
	})

	// The second link gets to the host by a redirect, which comes when a
	// request that holds a reply back is waiting for the place this one has:
	// the hop then waits for a place itself, with no rate limit yet.
	detour := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		wait(first)
		wait(almost)
		time.Sleep(settle)

		http.Redirect(w, r, limited.URL+"/b", http.StatusFound)
	})

	holding := serve(t, func(_ int, _ http.ResponseWriter, _ *http.Request) {
		switch held.Add(1) {
		case holders - 1:
			close(almost)
		case holders:
			close(full)
		}

		wait(limit)
		time.Sleep(settle)
	})

	// The requests that hold a place leave one after the other, after the
	// first two have theirs.
	settings := quick + "[host.\"" + strings.TrimPrefix(holding.URL, "http://") +
		"\"]\ninterval = \"20ms\"\nparallel = 20\n"
	links := []string{limited.URL + "/a", detour.URL + "/b"}

	for number := range holders {
		links = append(links, holding.URL+"/"+strconv.Itoa(number))
	}

	code, report := asked(t, linking(t, settings, links...))

	same(t, report, counted(len(links), len(links), len(links), 0, 0, 0))

	hits := limited.hits()
	if code != 0 || len(hits) != 3 || len(told) != 1 {
		t.Fatalf("status %d, and the host was asked %+v", code, hits)
	}

	for since := <-told; len(hits) > 1; hits = hits[1:] {
		if hits[1].at.Sub(since) < time.Second {
			t.Fatalf("the host said to wait at %s, and was asked %+v", since, hits)
		}
	}
}

func TestTheLongerRateLimitHolds(t *testing.T) {
	t.Parallel()

	var (
		got  atomic.Int32
		both = make(chan struct{})
	)

	// The first two requests are in flight together. One is told to wait
	// two seconds, and the other, answered after it, one.
	host := serve(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		nth := got.Add(1)
		if nth == 2 {
			close(both)
		}

		if nth > 2 {
			return
		}

		select {
		case <-both:
		case <-time.After(10 * time.Second):
		}

		w.Header().Set("Retry-After", "2")

		if nth == 2 {
			time.Sleep(200 * time.Millisecond)
			w.Header().Set("Retry-After", "1")
		}

		w.WriteHeader(http.StatusTooManyRequests)
	})

	code, report := asked(t, linking(t, quick, host.URL+"/a", host.URL+"/b"))

	same(t, report, counted(2, 2, 2, 0, 0, 0))

	hits := host.hits()
	if code != 0 || len(hits) != 4 || hits[2].at.Sub(hits[1].at) < 2*time.Second {
		t.Fatalf("status %d, and the host was asked %+v", code, hits)
	}
}

// A redirect that the patience leaves no time to follow is said so.
func TestARedirectThePatienceLeavesNoTimeFor(t *testing.T) {
	t.Parallel()

	last := serve(t, always(http.StatusOK))
	first := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, last.URL+r.URL.Path, http.StatusFound)
	})

	// The second request to the last host would leave after ten seconds.
	settings := quick + "[host.\"" + strings.TrimPrefix(last.URL, "http://") + "\"]\ninterval = \"10s\"\n"

	code, links := program(t, linking(t, settings, first.URL+"/a", first.URL+"/b"), nil, "-patience", "1s")

	details := []string{links[first.URL+"/a"].Detail, links[first.URL+"/b"].Detail}
	slices.Sort(details)

	same(t, timeless(strings.Join(details, "\n")),
		"\n302 at HH:MM:SS, no further request before the patience was spent")

	if code != 1 || len(last.hits()) != 1 {
		t.Fatalf("status %d, and the last host was asked %+v", code, last.hits())
	}
}

// The host's name does not exist: dead, in a run where the resolver gave a
// name its address, and unanswered in a run where it gave none. A name under
// .invalid is no link a run asks, and is reached by a redirect.
func TestANameThatDoesNotExist(t *testing.T) {
	t.Parallel()

	const nowhere = "http://anchorite.invalid/"

	// A proxy would answer for the name in the resolver's place.
	direct := []string{"NO_PROXY=*", "no_proxy=*"}

	moved := func(_ int, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, nowhere, http.StatusFound)
		}
	}

	t.Run("in a run where the resolver gave no name its address", func(t *testing.T) {
		t.Parallel()

		host := serve(t, moved)

		code, links := program(
			t,
			linking(t, "again = \"20ms\"\ntimeout = \"3s\"\n", host.URL+"/moved"),
			direct,
			"-patience",
			"30s",
		)
		if got := links[host.URL+"/moved"]; code != 1 || got.Answer != "unanswered" || len(got.Asked) != 4 {
			t.Fatalf("status %d, %+v", code, got)
		}
	})

	t.Run("in a run where the resolver gave a name its address", func(t *testing.T) {
		t.Parallel()

		_, err := net.DefaultResolver.LookupHost(t.Context(), "anchorite.invalid")
		if failed, is := errors.AsType[*net.DNSError](err); !is || !failed.IsNotFound {
			t.Skipf("no resolver here that says a name does not exist: %v", err)
		}

		host := serve(t, moved)

		named, err := url.Parse(host.URL)
		if err != nil {
			t.Fatal(err)
		}

		// The resolver is asked for localhost, and gives its address.
		local := "http://localhost:" + named.Port()

		dir := linking(t, "again = \"20ms\"\ntimeout = \"3s\"\n", local+"/there", local+"/moved")
		code, report := askedWith(t, dir, direct)

		same(t, report, "README.md:3: "+local+"/moved: dead: the name anchorite.invalid does not exist\n\n"+
			counted(2, 2, 1, 1, 0, 0))

		if code != 1 || len(host.to("/moved")) != 1 {
			t.Fatalf("status %d, and the host was asked %+v", code, host.hits())
		}
	})
}

// A run that is interrupted says so, and how far each link got; it is not
// complete.
func TestAnInterruptedRunIsNotComplete(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("a process is sent no interrupt on Windows")
	}

	came := make(chan struct{})
	host := serve(t, func(nth int, w http.ResponseWriter, r *http.Request) {
		if nth == 1 {
			close(came)
		}

		silent(nth, w, r)
	})

	run := start(t, linking(t, "timeout = \"50s\"\n", host.URL+"/"), nil)

	select {
	case <-came:
	case <-time.After(30 * time.Second):
		t.Fatal("the host was not asked")
	}

	if err := run.command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}

	code, report, stderr := run.ended(t)

	same(
		t,
		timeless(report),
		"README.md:1: "+host.URL+"/: unanswered: no reply before the run was interrupted at HH:MM:SS, "+
			"no second request before the run was interrupted\n\n"+counted(1, 1, 0, 0, 0, 1),
	)
	same(t, stderr, "anchorite: interrupted\n")

	if code != 2 {
		t.Fatalf("status %d", code)
	}
}
