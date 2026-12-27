package ask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"go.farcloser.world/xhttp/retry"
)

const (
	// DefaultAPI is the address of GitHub's GraphQL API.
	DefaultAPI = "https://api.github.com/graphql"
	// DefaultServer is the address GitHub's pages are under.
	DefaultServer = "https://github.com"

	// perRequest is the most links one request to the API carries.
	perRequest = 100
	// mostPlaces is the most places a link's ref may end that are asked. A
	// place is written whole: a link of many segments would ask for the
	// square of its length.
	mostPlaces = 64
	// mostReply is the most of a reply of the API's that is read.
	mostReply = 8 << 20

	// Rejected is the detail of a link the API was asked about, or was to
	// be, with a token GitHub does not take.
	Rejected = "GitHub rejected the token"

	fromAPI = "GitHub's API: "
)

var (
	// ErrNoAddress is a variable that holds no web address.
	ErrNoAddress = errors.New("no address")
	// ErrCarried is an address of the API's that a network would carry a
	// token to in the clear.
	ErrCarried = errors.New("the API is asked over https only, or at a loopback address")
	// ErrNoToken is a token that holds what no token has, and that no
	// request carries: a line feed at its end, as a file's last line has.
	ErrNoToken = errors.New("GH_TOKEN holds a space or a control character: it is no token, and is not sent")
)

// GitHub is where a run asks GitHub about a link, and as whom.
type GitHub struct {
	// Token is sent to API, and to nothing else. With none, a link to GitHub
	// is a web address like any other.
	Token string
	// API is the address of GitHub's GraphQL API.
	API *url.URL
	// Server is the address GitHub's pages are under, with no slash at its
	// end.
	Server string
}

// At reads where GitHub is from what the environment says, an empty string
// being a variable that is not set. With an error it returns a GitHub that
// has no token.
func At(token, api, server string) (GitHub, error) {
	hub := GitHub{Server: DefaultServer}

	if server != "" {
		pages, err := url.Parse(server)
		if err != nil || pages.Hostname() == "" || pages.Scheme != plain && pages.Scheme != secure {
			return hub, fmt.Errorf("GITHUB_SERVER_URL %s: %w", server, ErrNoAddress)
		}

		pages.Scheme, pages.Host = strings.ToLower(pages.Scheme), strings.ToLower(pages.Host)
		hub.Server = strings.TrimSuffix(pages.Scheme+"://"+pages.Host+pages.EscapedPath(), "/")
	}

	if api == "" {
		api = DefaultAPI
	}

	asked, err := url.Parse(api)
	if err != nil || asked.Hostname() == "" || asked.Scheme != plain && asked.Scheme != secure {
		return hub, fmt.Errorf("GITHUB_GRAPHQL_URL %s: %w", api, ErrNoAddress)
	}

	if loop, _ := netip.ParseAddr(asked.Hostname()); asked.Scheme != secure && !loop.IsLoopback() {
		return hub, fmt.Errorf("GITHUB_GRAPHQL_URL %s: %w", api, ErrCarried)
	}

	if strings.ContainsFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return hub, ErrNoToken
	}

	hub.Token, hub.API = token, asked

	return hub, nil
}

// shaped is a link to GitHub of a shape the API answers for.
type shaped struct {
	address     string
	owner, name string
	// readings is what is asked of the repository, one for each place the
	// link's ref may end. A link that has one of them is alive. A link to
	// the repository itself has none.
	readings []reading
	// lack is what a link is said to have none of, when the API has nothing
	// to say.
	lack string
}

// Shaped says whether an address is a link to GitHub of a shape the API
// answers for.
func (g GitHub) Shaped(address string) bool {
	_, is := g.shape(address)

	return is
}

// reading is one way a link may be read: what it asks of the repository, and
// what GitHub's pages want of it that the API does not.
type reading struct {
	field string
	// kind is the type the object must be of, where the pages take one alone.
	kind string
	// bar is asked beside the field, and makes the reading none when it
	// comes back as a thing of the type barred: the API has the object, and
	// the pages do not show it.
	bar, barred string
}

// fields returns what a reading asks: its field, and its bar when it has one.
func (r reading) fields() []string {
	if r.bar == "" {
		return []string{r.field}
	}

	return []string{r.field, r.bar}
}

// has reports whether a reading has its object among the fields a
// repository came back with.
func (r reading) has(under map[string]json.RawMessage) bool {
	is, there := kind(under[r.field])
	if !there || r.kind != "" && is != r.kind {
		return false
	}

	barring, _ := kind(under[r.bar])

	return r.bar == "" || barring != r.barred
}

// shape reads an address as one of the design's shapes. The shape is exact:
// an address with one segment more is a web address like any other.
func (g GitHub) shape(address string) (shaped, bool) {
	const repository = 2

	segments, under := g.segments(address)
	if !under || len(segments) < repository {
		return shaped{}, false
	}

	link := shaped{address: address, owner: segments[0], name: segments[1], lack: "repository"}
	if len(segments) == repository {
		return link, true
	}

	link.lack, link.readings = asks(segments[repository], segments[repository+1:])

	return link, len(link.readings) > 0
}

// segments returns the segments of the path of an address under GitHub's
// pages, as they read. A path with an empty segment has none.
func (g GitHub) segments(address string) ([]string, bool) {
	rest, under := strings.CutPrefix(address, g.Server+"/")
	if !under {
		return nil, false
	}

	rest, _, _ = strings.Cut(rest, "#")
	rest, _, _ = strings.Cut(rest, "?")
	segments := strings.Split(rest, "/")

	for position, segment := range segments {
		text, err := url.PathUnescape(segment)
		if err != nil || text == "" {
			return nil, false
		}

		segments[position] = text
	}

	return segments, true
}

// asks returns what a link into a repository asks of it, and what the link
// lacks when the repository has none of it. kind is the segment after the
// repository's, and more the ones after it. A link of no shape asks nothing.
func asks(kind string, more []string) (lack string, readings []reading) {
	switch {
	case kind == "commit" && len(more) == 1:
		// A commit's page is of a commit's id or of a branch's name: the
		// API reads a tag's name as its commit, and the page does not.
		return "commit", []reading{{
			field: "object(expression: " + quoted(more[0]) + ")", kind: "Commit",
			bar: "ref(qualifiedName: " + quoted("refs/tags/"+more[0]) + ")", barred: "Ref",
		}}
	case (kind == "issues" || kind == "pull") && len(more) == 1:
		// A number GraphQL's Int does not hold fails the whole request.
		number, err := strconv.ParseInt(more[0], 10, 32)
		if err != nil || number < 1 || strings.TrimLeft(more[0], "0123456789") != "" {
			return "", nil
		}

		return "issue or pull request", []reading{
			{field: "issueOrPullRequest(number: " + strconv.FormatInt(number, 10) + ")"},
		}
	case kind == "releases" && len(more) > 1 && more[0] == "tag":
		return "tag", []reading{
			{field: "ref(qualifiedName: " + quoted("refs/tags/"+strings.Join(more[1:], "/")) + ")"},
		}
	case kind == "tree", kind == "blob":
		return "file or directory", places(kind, more)
	}

	return "", nil
}

// places returns the readings of a link to a file or a directory, one for
// each place its ref may end. A blob is a file of a ref, and a tree may be
// the ref's own: a blob with a ref alone, as a tree with none, has none.
func places(kind string, more []string) []reading {
	ends := len(more)
	if kind == "blob" {
		ends--
	}

	if ends < 1 || ends > mostPlaces {
		return nil
	}

	readings := make([]reading, 0, ends)

	for end := 1; end <= ends; end++ {
		place := strings.Join(more[:end], "/") + ":" + strings.Join(more[end:], "/")
		readings = append(readings, reading{field: "object(expression: " + quoted(place) + ")"})
	}

	// An id may be a tag's own, which the API reads as the tag's commit
	// and no page does: asked by itself, it then comes back as a tag.
	if id.MatchString(more[0]) {
		readings[0].bar, readings[0].barred = "object(expression: "+quoted(more[0])+")", "Tag"
	}

	return readings
}

// id matches what may be the id of an object of git's, whole or cut short.
var id = regexp.MustCompile(`^[0-9A-Fa-f]{4,40}$`)

// quoted is a string as a GraphQL document writes one: every string of
// JSON's is one of GraphQL's.
func quoted(text string) string {
	out, err := json.Marshal(text)
	if err != nil {
		return `""`
	}

	return string(out)
}

// document is one request's worth of links as GraphQL asks them: each
// repository under an alias, and in it each field under another.
type document struct {
	text string
	// repository is the alias of each link's repository, and readings what
	// is asked for the link, the field and the bar of each being the aliases
	// they are asked under.
	repository []string
	readings   [][]reading
}

func written(links []shaped) document {
	doc := document{repository: make([]string, len(links)), readings: make([][]reading, len(links))}
	aliases := map[string]string{}

	var (
		order  []string
		bodies = map[string]*strings.Builder{}
	)

	for position, link := range links {
		key := quoted(link.owner) + ", name: " + quoted(link.name)

		alias, known := aliases[key]
		if !known {
			alias = "r" + strconv.Itoa(len(order))
			aliases[key] = alias
			order = append(order, key)
			bodies[key] = &strings.Builder{}
		}

		doc.repository[position] = alias

		for split, read := range link.readings {
			under := read
			under.field = "l" + strconv.Itoa(position) + "s" + strconv.Itoa(split)
			bodies[key].WriteString(" " + under.field + ": " + read.field + " { __typename }")

			if read.bar != "" {
				under.bar = "l" + strconv.Itoa(position) + "b" + strconv.Itoa(split)
				bodies[key].WriteString(" " + under.bar + ": " + read.bar + " { __typename }")
			}

			doc.readings[position] = append(doc.readings[position], under)
		}
	}

	var text strings.Builder

	text.WriteString("query {")

	for _, key := range order {
		text.WriteString(
			" " + aliases[key] + ": repository(owner: " + key + ") { __typename" + bodies[key].String() + " }",
		)
	}

	text.WriteString(" }")
	doc.text = text.String()

	return doc
}

// fault is one error of a reply of the API's.
type fault struct {
	Type    string `json:"type"`
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

// leads returns where a fault's path leads, as faults names it: through two
// aliases at most, a repository's and a field's.
func (f fault) leads() string {
	const aliases = 2

	var names []string

	for _, step := range f.Path {
		name, is := step.(string)
		if !is || len(names) == aliases {
			break
		}

		names = append(names, name)
	}

	return strings.Join(names, "/")
}

// answer is a reply of the API's. Message is what GitHub sends in place of
// the rest, with a status that is not 200.
type answer struct {
	Data    map[string]map[string]json.RawMessage `json:"data"`
	Errors  []fault                               `json:"errors"`
	Message string                                `json:"message"`
}

// faults is the errors of a reply, by where their paths lead: to a
// repository, by its alias, or to a field of one, by both aliases. stray has
// the ones that lead to nothing the document asked.
type faults struct {
	led   map[string][]fault
	stray []fault
}

func (a answer) faults(doc document) faults {
	sorted := faults{led: map[string][]fault{}}
	asked := map[string]bool{}

	for position, repository := range doc.repository {
		asked[repository] = true

		for _, read := range doc.readings[position] {
			for _, field := range read.fields() {
				asked[repository+"/"+field] = true
			}
		}
	}

	for _, failed := range a.Errors {
		if key := failed.leads(); asked[key] {
			sorted.led[key] = append(sorted.led[key], failed)
		} else {
			sorted.stray = append(sorted.stray, failed)
		}
	}

	return sorted
}

// link answers for one link by the first row of the design's table it fits.
func (a answer) link(link shaped, repository string, readings []reading, faults faults) attempt {
	failed := slices.Clone(faults.led[repository])

	if under := a.Data[repository]; under != nil {
		if len(readings) == 0 {
			return attempt{answer: Alive}
		}

		for _, read := range readings {
			before := len(failed)

			for _, field := range read.fields() {
				failed = append(failed, faults.led[repository+"/"+field]...)
			}

			// A bar that came back with an error bars nothing, and its
			// null does not say that no such thing is there.
			if len(failed) == before && read.has(under) {
				return attempt{answer: Alive}
			}
		}
	}

	// GitHub sends a null with an error as it sends one without.
	if tried, is := mistaken(failed); is {
		return tried
	}

	// An error that is no link's says that the reply is not whole: a null
	// beside it is not GitHub saying that the thing is not there.
	if len(faults.stray) > 0 {
		return faults.stray[0].attempt(Unanswered)
	}

	what := fromAPI + "no such " + link.lack

	return attempt{answer: Dead, what: what, short: what}
}

// kind is the type of the object a field came back as, when it came back as
// one.
func kind(value json.RawMessage) (string, bool) {
	var object map[string]string

	if json.Unmarshal(value, &object) != nil || object == nil {
		return "", false
	}

	return object["__typename"], true
}

// mistaken answers for a link by its own errors, when it has one: the first
// row of the design's table that one of them fits.
func mistaken(failed []fault) (attempt, bool) {
	for _, row := range []struct {
		kind   string
		answer Answer
	}{{"NOT_FOUND", Dead}, {"FORBIDDEN", Refused}, {"", Unanswered}} {
		for _, one := range failed {
			if row.kind == "" || one.Type == row.kind {
				return one.attempt(row.answer), true
			}
		}
	}

	return attempt{}, false
}

// attempt is a link answered by an error.
func (f fault) attempt(answer Answer) attempt {
	what := fromAPI + f.Message
	if f.Message == "" {
		what = fromAPI + f.Type
	}

	return attempt{answer: answer, what: what, short: what}
}

// round is one request to the API, and what it says of each of its links.
type round struct {
	// sent says that the request was made, and rejected that GitHub does
	// not take the token: by this reply, or by one before it.
	sent, rejected bool
	tried          []attempt
}

// post asks the API about one request's worth of links.
func (a *asking) post(ctx context.Context, links []shaped) round {
	doc := written(links)

	body, err := json.Marshal(map[string]string{"query": doc.text})
	if err != nil {
		return round{}
	}

	var (
		reply            answer
		parsed, answered bool
	)

	got, was := a.request(ctx, call{
		address: a.settings.GitHub.API, query: body,
		arrived: func(status int, header http.Header, body []byte) {
			parsed = json.Unmarshal(body, &reply) == nil
			answered = parsed && status == http.StatusOK && reply.Data != nil

			if !answered {
				a.limited(status, header)
			}
		},
	})
	if !was {
		return round{rejected: a.rejected.Load()}
	}

	if answered {
		faults := reply.faults(doc)
		out := round{sent: true, tried: make([]attempt, len(links))}

		for position, link := range links {
			out.tried[position] = reply.link(link, doc.repository[position], doc.readings[position], faults)
			out.tried[position].asked = []Request{got.Request}
		}

		return out
	}

	what := got.Detail
	if !got.failed {
		what = strconv.Itoa(got.Status) + " from GitHub's API"

		switch {
		case !parsed:
		case reply.Message != "":
			what += ": " + reply.Message
		case len(reply.Errors) > 0 && reply.Errors[0].Message != "":
			what += ": " + reply.Errors[0].Message
		}
	}

	out := round{sent: true, rejected: got.Status == http.StatusUnauthorized, tried: make([]attempt, len(links))}
	for position := range links {
		out.tried[position] = attempt{answer: Unanswered, asked: []Request{got.Request}, what: what, short: what}
	}

	return out
}

// limited does what follows a reply of the API's that answers for none of
// its links: the first row of the design's table the reply fits.
func (a *asking) limited(status int, header http.Header) {
	api := a.host(a.settings.GitHub.API)
	now := time.Now()

	switch wait, told := retry.After(header); {
	case status == http.StatusUnauthorized:
		a.rejected.Store(true)
		// No other request goes to the API: one that waits for it waits
		// past the end of the run.
		api.pause(a.end.Add(time.Hour))
	case header.Get("X-Ratelimit-Remaining") == "0":
		until := now.Add(a.settings.Config.Again)
		if reset, err := strconv.ParseInt(header.Get("X-Ratelimit-Reset"), 10, 64); err == nil {
			until = time.Unix(reset, 0)
		}

		api.pause(until)
	case told:
		api.pause(now.Add(wait))
	case status == http.StatusOK, status == http.StatusForbidden, status == http.StatusTooManyRequests:
		api.pause(now.Add(a.settings.Config.Again))
	}
}

// github asks the API about one request's worth of links, a second time
// about those it left unanswered, and GitHub's pages about those it calls
// dead: the page is what a reader gets, and GitHub has pages the API knows
// nothing of.
func (a *asking) github(ctx context.Context, links []shaped) []found {
	met := make([]found, len(links))
	one := a.post(ctx, links)

	var again []int

	for position := range links {
		a.names.firstOver()

		met[position] = one.found(position, found{undone: noRequest})
		if met[position].undone == noSecondRequest {
			again = append(again, position)
		}
	}

	if len(again) > 0 && a.sleep(ctx, one.tried[0].asked[0].At.Add(a.settings.Config.Again)) == nil {
		second := make([]shaped, len(again))
		for position, link := range again {
			second[position] = links[link]
		}

		two := a.post(ctx, second)

		for position, link := range again {
			met[link] = two.found(position, met[link])
		}
	}

	a.pages(ctx, links, met)

	return met
}

// pages asks GitHub's pages about the links the API calls dead, and gives
// each the page's answer.
func (a *asking) pages(ctx context.Context, links []shaped, met []found) {
	var pages sync.WaitGroup

	for position, link := range links {
		// A link of a request that was not made has no attempt.
		told := met[position]
		if len(told.attempts) == 0 || told.attempts[len(told.attempts)-1].answer != Dead {
			continue
		}

		pages.Go(func() {
			page := a.target(ctx, link.address, false)

			// Where both call the link dead, the report says so.
			if last := len(page.attempts) - 1; page.undone == "" && page.attempts[last].answer == Dead {
				page.attempts[last].what += " (" + told.attempts[len(told.attempts)-1].what + ")"
			}

			met[position] = found{attempts: append(told.attempts, page.attempts...), undone: page.undone}
		})
	}

	pages.Wait()
}

// found is what a round leaves of one of its links. before is what the link
// had before the round, which is what it keeps when no request was made.
func (r round) found(position int, before found) found {
	switch {
	case !r.sent && r.rejected:
		return found{attempts: before.attempts, said: Rejected}
	case !r.sent:
		return before
	}

	after := found{attempts: append(before.attempts, r.tried[position])}

	switch {
	case r.rejected:
		after.said = Rejected
	case len(after.attempts) == 1 && r.tried[position].answer == Unanswered:
		// An unanswered link is asked a second time, and no more.
		after.undone = noSecondRequest
	}

	return after
}
