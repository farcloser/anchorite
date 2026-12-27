// The contract of `anchorite check` for the links to GitHub, from
// docs/design.md:
//
//   - With a token, a link to GitHub of one of the design's shapes is asked
//     of GitHub's GraphQL API and not of the page. The shape is exact, once
//     the query is dropped: any other link to GitHub is a web target.
//   - A ref may hold a `/`: every place it may end is asked in the same
//     request, and the link is alive when one of them is there.
//   - One request carries up to a hundred links, of any number of
//     repositories.
//   - A reply that is a 200 with a `data` answers each of its links, by the
//     first row of the table the link fits, an error before a `null`. A link
//     that is dead by the table is then asked as a page, and the page's
//     answer is the link's.
//   - Any other reply answers for none of its links: they are unanswered, and
//     asked again, except after a 401, which ends the asking of the API and
//     the run with status 2. A rate limit pauses the API as it does any host.
//   - The token is read from GH_TOKEN, sent to the API's address and to
//     nothing else, over https or to a loopback address, and never printed.
//     Without one a link to GitHub is a web target, and anchorite says so
//     once.
//
// GitHub is two local servers: one that speaks enough GraphQL to answer the
// documents anchorite writes, and one for the pages.

package main_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	token = "a-token-of-the-test"
	// there is a thing GitHub has, and is the start of one that has a type:
	// `there Commit`.
	there = "there"
	// commit, tag and ref are things of the types the API is asked for.
	commit = there + " Commit"
	tag    = there + " Tag"
	ref    = there + " Ref"

	notFound  = "NOT_FOUND"
	forbidden = "FORBIDDEN"
)

// posted is one request the API got.
type posted struct {
	at                                  time.Time
	method, query, authorization, agent string
}

// paged is one request GitHub's pages got.
type paged struct {
	path, authorization string
}

// github is a local GitHub. Its API has the repositories and the things
// `has` names: a repository as `owner/name`, and a thing of one as
// `owner/name ` and the field that asks for it. Each is `there`, with its
// type after it when it has one, or the type of the error it comes back with; a repository `has` does not name comes
// back with NOT_FOUND, and a thing it does not name with a null and no
// error, as GitHub sends them.
type github struct {
	api, pages *httptest.Server
	has        map[string]string
	// instead answers a request to the API in its place, when it returns
	// true. nth counts the requests, from 1.
	instead func(nth int, w http.ResponseWriter) bool
	// page is the status of every page but the ones moved names, by their
	// paths, which answer with a 302 to the path they are given.
	page  int
	moved map[string]string

	mu         sync.Mutex
	posts      []posted
	pagesAsked []paged
}

func hub(t *testing.T, has map[string]string) *github {
	t.Helper()

	made := &github{has: has, page: http.StatusNotFound}
	made.api = httptest.NewServer(http.HandlerFunc(made.asked))
	made.pages = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		made.mu.Lock()
		made.pagesAsked = append(made.pagesAsked, paged{path: r.URL.Path, authorization: r.Header.Get("Authorization")})
		made.mu.Unlock()

		if to, is := made.moved[r.URL.Path]; is {
			http.Redirect(w, r, to, http.StatusFound)

			return
		}

		w.WriteHeader(made.page)
	}))

	t.Cleanup(made.api.Close)
	t.Cleanup(made.pages.Close)

	return made
}

// env is what tells a run where this GitHub is, with a token.
func (g *github) env() []string {
	return []string{
		"GH_TOKEN=" + token,
		"GITHUB_GRAPHQL_URL=" + g.api.URL + "/graphql",
		"GITHUB_SERVER_URL=" + g.pages.URL,
	}
}

func (g *github) posted() []posted {
	g.mu.Lock()
	defer g.mu.Unlock()

	return slices.Clone(g.posts)
}

func (g *github) paged() []paged {
	g.mu.Lock()
	defer g.mu.Unlock()

	return slices.Clone(g.pagesAsked)
}

const quotedText = `"(?:[^"\\]|\\.)*"`

var (
	asksField = regexp.MustCompile(`(l\d+[sb]\d+): (\w+\(\w+: (?:` + quotedText + `|\d+)\)) \{ __typename \}`)
	asksOne   = regexp.MustCompile(`(r\d+): repository\(owner: (` + quotedText + `), name: (` + quotedText +
		`)\) \{ __typename((?: l\d+[sb]\d+: \w+\(\w+: (?:` + quotedText + `|\d+)\) \{ __typename \})*) \}`)
)

// asked is the API: it reads the document as anchorite writes one, and
// answers a document it cannot read whole with a 400.
func (g *github) asked(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	var sent struct {
		Query string `json:"query"`
	}

	_ = json.Unmarshal(body, &sent)

	g.mu.Lock()
	g.posts = append(g.posts, posted{
		at: time.Now(), method: r.Method, query: sent.Query,
		authorization: r.Header.Get("Authorization"), agent: r.UserAgent(),
	})
	nth := len(g.posts)
	g.mu.Unlock()

	if g.instead != nil && g.instead(nth, w) {
		return
	}

	type fault struct {
		Type    string `json:"type"`
		Path    []any  `json:"path"`
		Message string `json:"message"`
	}

	data := map[string]any{}
	faults := []fault{}

	var read strings.Builder

	read.WriteString("query {")

	for _, one := range asksOne.FindAllStringSubmatch(sent.Query, -1) {
		read.WriteString(" " + one[0])

		var owner, name string

		_ = json.Unmarshal([]byte(one[2]), &owner)
		_ = json.Unmarshal([]byte(one[3]), &name)

		key := owner + "/" + name

		switch g.has[key] {
		case there:
		case "":
			data[one[1]] = nil
			faults = append(faults, fault{
				Type: notFound, Path: []any{one[1]},
				Message: "Could not resolve to a Repository with the name '" + key + "'.",
			})

			continue
		default:
			data[one[1]] = nil
			faults = append(faults, fault{Type: g.has[key], Path: []any{one[1]}, Message: g.has[key] + " " + key})

			continue
		}

		things := map[string]any{"__typename": "Repository"}

		for _, field := range asksField.FindAllStringSubmatch(one[4], -1) {
			switch state := g.has[key+" "+field[2]]; {
			case state == there:
				things[field[1]] = map[string]string{"__typename": "Thing"}
			case strings.HasPrefix(state, there+" "):
				things[field[1]] = map[string]string{"__typename": strings.TrimPrefix(state, there+" ")}
			case state == "":
				things[field[1]] = nil
			default:
				things[field[1]] = nil
				faults = append(faults, fault{
					Type: state, Path: []any{one[1], field[1]}, Message: state + " " + key + " " + field[2],
				})
			}
		}

		data[one[1]] = things
	}

	if read.String()+" }" != sent.Query || r.Method != http.MethodPost ||
		r.Header.Get("Content-Type") != "application/json" || r.ContentLength != int64(len(body)) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"message": "a request the test's API does not read"}`)

		return
	}

	reply := map[string]any{"data": data}
	if len(faults) > 0 {
		reply["errors"] = faults
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

// With a token, a link of each shape is asked of the API, in one request
// that carries the token, and no page is asked. The query a link carries is
// dropped.
func TestALinkOfAShapeIsAskedOfTheAPI(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{
		"o/r":                               there,
		`o/r object(expression: "0f689cc")`: commit,
		`o/r object(expression: "trunk")`:   commit,
		`o/r object(expression: "0f689cc:README.md")`:      there,
		`o/r object(expression: "main:README.md")`:         there,
		`o/r object(expression: "main:docs")`:              there,
		`o/r object(expression: "main:")`:                  there,
		`o/r object(expression: "main:a b/c\"d.md")`:       there,
		`o/r issueOrPullRequest(number: 7)`:                there,
		`o/r issueOrPullRequest(number: 8)`:                there,
		`o/r ref(qualifiedName: "refs/tags/v1.0.0")`:       there,
		`o/r ref(qualifiedName: "refs/tags/release/v2.0")`: there,
		"other/thing": there,
	})

	under := site.pages.URL
	links := []string{
		under + "/o/r",
		under + "/o/r/commit/0f689cc",
		under + "/o/r/commit/trunk",
		under + "/o/r/blob/0f689cc/README.md",
		under + "/o/r/blob/main/README.md",
		under + "/o/r/tree/main/docs",
		under + "/o/r/tree/main",
		under + "/o/r/blob/main/a%20b/c%22d.md",
		under + "/o/r/issues/7",
		under + "/o/r/issues/7?plain=1",
		under + "/o/r/pull/8",
		under + "/o/r/releases/tag/v1.0.0",
		under + "/o/r/releases/tag/release/v2.0",
		under + "/other/thing",
	}

	code, reported := program(t, linking(t, quick, links...), site.env())
	if code != 0 || len(reported) != len(links) {
		t.Fatalf("status %d, %d links: %+v", code, len(reported), reported)
	}

	for _, link := range links {
		got := reported[link]
		if got.Answer != "alive" || len(got.Asked) != 1 || got.Asked[0].URL != site.api.URL+"/graphql" ||
			got.Asked[0].Status != http.StatusOK || got.Asked[0].Detail != "OK" {
			t.Errorf("%s: %+v", link, got)
		}
	}

	posts := site.posted()
	if len(posts) != 1 || len(site.paged()) != 0 {
		t.Fatalf("%d requests to the API, pages asked: %+v", len(posts), site.paged())
	}

	if posts[0].authorization != "bearer "+token || posts[0].agent != whoAsks {
		t.Fatalf("%+v", posts[0])
	}
}

// The document is GraphQL as GitHub reads it: a repository once, however
// many of its links are asked.
func TestTheDocumentAsksARepositoryOnce(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there, "o/r issueOrPullRequest(number: 7)": there})
	under := site.pages.URL

	code, _ := program(t, linking(t, quick, under+"/o/r/issues/7", under+"/p/q", under+"/o/r/commit/abc"), site.env())
	if code != 1 {
		t.Fatalf("status %d", code)
	}

	same(t, site.posted()[0].query, `query {`+
		` r0: repository(owner: "o", name: "r") { __typename`+
		` l0s0: issueOrPullRequest(number: 7) { __typename }`+
		` l2s0: object(expression: "abc") { __typename }`+
		` l2b0: ref(qualifiedName: "refs/tags/abc") { __typename } }`+
		` r1: repository(owner: "p", name: "q") { __typename } }`)
}

// The shape is exact: a link to GitHub with a segment more, or with no
// number where one goes, is a web target like any other, and the token does
// not go with it.
func TestALinkOfNoShapeIsAskedAsAPage(t *testing.T) {
	t.Parallel()

	site := hub(t, nil)
	site.page = http.StatusOK
	under := site.pages.URL

	links := []string{
		under + "/o",
		under + "/o/r/",
		under + "/o/r/pull/7/files",
		under + "/o/r/actions/runs/5",
		under + "/o/r/issues",
		under + "/o/r/issues/x7",
		under + "/o/r/issues/-7",
		under + "/o/r/issues/+7",
		under + "/o/r/issues/0",
		under + "/o/r/issues/2147483648",
		under + "/o/r/commit/abc/checks",
		under + "/o/r/blob/main",
		under + "/o/r/tree",
		under + "/o/r/tree/main/",
		under + "/o/r/releases",
		under + "/o/r/releases/tag",
		under + "/o/r/releases/latest/v1",
		under + "/o/r/wiki",
		under + "//o/r",
	}

	code, reported := program(t, linking(t, quick, links...), site.env())
	if code != 0 || len(reported) != len(links) {
		t.Fatalf("status %d, %d links: %+v", code, len(reported), reported)
	}

	if posts := site.posted(); len(posts) != 0 {
		t.Fatalf("the API was asked: %+v", posts)
	}

	pages := site.paged()
	if len(pages) != len(links) {
		t.Fatalf("%d pages asked: %+v", len(pages), pages)
	}

	for _, page := range pages {
		if page.authorization != "" {
			t.Errorf("%s was sent %q", page.path, page.authorization)
		}
	}
}

// A ref may hold a `/`: each place it may end is asked, in one request, and
// the link is alive when one of them is there. A blob is a file of a ref,
// and a tree may be the ref itself.
func TestEveryPlaceARefMayEndIsAsked(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{
		"o/r": there,
		`o/r object(expression: "release/1.2:README.md")`: there,
		`o/r object(expression: "release/1.2:")`:          there,
	})
	under := site.pages.URL

	code, report := askedWith(t, linking(t, quick,
		under+"/o/r/blob/release/1.2/README.md",
		under+"/o/r/tree/release/1.2",
		under+"/o/r/blob/release/1.3/README.md",
	), site.env())

	same(t, report, "README.md:5: "+under+"/o/r/blob/release/1.3/README.md: dead: "+
		"404 Not Found (GitHub's API: no such file or directory)\n\n"+counted(3, 3, 2, 1, 0, 0))

	if code != 1 {
		t.Fatalf("status %d", code)
	}

	posts := site.posted()
	if len(posts) != 1 {
		t.Fatalf("%d requests", len(posts))
	}

	same(t, posts[0].query, `query { r0: repository(owner: "o", name: "r") { __typename`+
		` l0s0: object(expression: "release:1.2/README.md") { __typename }`+
		` l0s1: object(expression: "release/1.2:README.md") { __typename }`+
		` l1s0: object(expression: "release:1.2") { __typename }`+
		` l1s1: object(expression: "release/1.2:") { __typename }`+
		` l2s0: object(expression: "release:1.3/README.md") { __typename }`+
		` l2s1: object(expression: "release/1.3:README.md") { __typename } } }`)
}

// Each place is written whole: a link with more of them than 64 is a page,
// and asks the API nothing.
func TestALinkOfMorePlacesThanAreAskedIsAPage(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there})
	site.page = http.StatusOK
	under := site.pages.URL

	// A tree may be the ref's own, and a blob is a file of it.
	deep := strings.Repeat("a/", 63) + "a"

	code, reported := program(t, linking(t, quick,
		under+"/o/r/tree/"+deep,
		under+"/o/r/blob/"+deep+"/b",
		under+"/o/r/tree/"+deep+"/b",
		under+"/o/r/blob/"+deep+"/b/c",
	), site.env())
	if code != 0 || len(reported) != 4 {
		t.Fatalf("status %d, %+v", code, reported)
	}

	posts := site.posted()
	if len(posts) != 1 {
		t.Fatalf("%d requests", len(posts))
	}

	if places := strings.Count(posts[0].query, "object(expression: "); places != 2*64 {
		t.Fatalf("%d places asked", places)
	}

	// The API has none of the first two, which are asked as pages for it.
	if pages := site.paged(); len(pages) != 4 {
		t.Fatalf("%d pages asked: %+v", len(pages), pages)
	}
}

// Each row of the table a link is answered by: an error of the link's own,
// or of its repository, before a null; an unanswered link is asked again,
// alone.
func TestALinkIsAnsweredByTheFirstRowItFits(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{
		"o/r":                                        there,
		"o/r issueOrPullRequest(number: 1)":          notFound,
		"o/r issueOrPullRequest(number: 2)":          forbidden,
		"o/r issueOrPullRequest(number: 3)":          "SERVICE_UNAVAILABLE",
		`o/r object(expression: "main:a/b")`:         forbidden,
		`o/r ref(qualifiedName: "refs/tags/v1.0.0")`: there,
		"closed/r": forbidden,
		"odd/r":    "INTERNAL",
	})
	under := site.pages.URL

	code, report := askedWith(t, linking(t, quick,
		under+"/o/r/issues/1",
		under+"/o/r/issues/2",
		under+"/o/r/issues/3",
		under+"/o/r/commit/abc",
		under+"/o/r/releases/tag/v9",
		under+"/o/r/issues/9",
		under+"/o/r/tree/main/a/b",
		under+"/gone/r/issues/1",
		under+"/closed/r/blob/main/a.md",
		under+"/odd/r/releases/tag/v1",
		under+"/closed/r",
		under+"/o/r/releases/tag/v1.0.0",
	), site.env())

	said := "GitHub's API: "
	twice := func(what string) string { return what + " at HH:MM:SS, " + what + " at HH:MM:SS\n" }

	same(t, report, ""+
		"README.md:1: "+under+"/o/r/issues/1: dead: 404 Not Found ("+said+
		"NOT_FOUND o/r issueOrPullRequest(number: 1))\n"+
		"README.md:3: "+under+"/o/r/issues/2: refused: "+said+"FORBIDDEN o/r issueOrPullRequest(number: 2)\n"+
		"README.md:5: "+under+"/o/r/issues/3: unanswered: "+
		twice(said+"SERVICE_UNAVAILABLE o/r issueOrPullRequest(number: 3)")+
		"README.md:7: "+under+"/o/r/commit/abc: dead: 404 Not Found ("+said+"no such commit)\n"+
		"README.md:9: "+under+"/o/r/releases/tag/v9: dead: 404 Not Found ("+said+"no such tag)\n"+
		"README.md:11: "+under+"/o/r/issues/9: dead: 404 Not Found ("+said+"no such issue or pull request)\n"+
		"README.md:13: "+under+"/o/r/tree/main/a/b: refused: "+said+"FORBIDDEN o/r object(expression: \"main:a/b\")\n"+
		"README.md:15: "+under+"/gone/r/issues/1: dead: 404 Not Found ("+said+
		"Could not resolve to a Repository with the name 'gone/r'.)\n"+
		"README.md:17: "+under+"/closed/r/blob/main/a.md: refused: "+said+"FORBIDDEN closed/r\n"+
		"README.md:19: "+under+"/odd/r/releases/tag/v1: unanswered: "+twice(said+"INTERNAL odd/r")+
		"README.md:21: "+under+"/closed/r: refused: "+said+"FORBIDDEN closed/r\n\n"+
		counted(12, 12, 1, 5, 4, 2))

	if code != 1 {
		t.Fatalf("status %d", code)
	}

	// A page is asked for each link the API calls dead, and for no other.
	posts := site.posted()
	if len(posts) != 2 || len(site.paged()) != 5 {
		t.Fatalf("%d requests to the API, pages asked: %+v", len(posts), site.paged())
	}

	same(t, posts[1].query, `query {`+
		` r0: repository(owner: "o", name: "r") { __typename l0s0: issueOrPullRequest(number: 3) { __typename } }`+
		` r1: repository(owner: "odd", name: "r") { __typename`+
		` l1s0: ref(qualifiedName: "refs/tags/v1") { __typename } } }`)
}

// The API reads a tag as the commit it is of, and GitHub's pages do not: a
// commit's page is of a commit's id or of a branch's name, and no page is of
// the id of a tag. Such a link is asked as a page, whose answer is the link's.
func TestATagTheAPIReadsAsItsCommitIsAskedAsAPage(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{
		"o/r": there,
		// The id of a tag, whole and cut short: the API has the file under
		// it, and the commit it is of.
		`o/r object(expression: "b12c2a6a0834a5b8c12b1c0eb36704f698de5bac:a.md")`: there,
		`o/r object(expression: "b12c2a6a0834a5b8c12b1c0eb36704f698de5bac:")`:     there,
		`o/r object(expression: "b12c2a6a0834a5b8c12b1c0eb36704f698de5bac")`:      tag,
		`o/r object(expression: "b12c2a6:a.md")`:                                  there,
		`o/r object(expression: "b12c2a6")`:                                       tag,
		// An id is one in capitals too.
		`o/r object(expression: "B12C2A6:a.md")`: there,
		`o/r object(expression: "B12C2A6")`:      tag,
		// The name of a tag, which the API reads as its commit.
		`o/r object(expression: "v1.0.0")`:           commit,
		`o/r ref(qualifiedName: "refs/tags/v1.0.0")`: ref,
		`o/r object(expression: "v1.0.0:a.md")`:      there,
		// A tree is no commit.
		`o/r object(expression: "4b825dc")`: there + " Tree",
		// A name that is a branch's, and could be an id.
		`o/r object(expression: "cafe:a.md")`: there,
		`o/r object(expression: "cafe")`:      commit,
	})

	under := site.pages.URL
	pages := []string{
		under + "/o/r/blob/b12c2a6a0834a5b8c12b1c0eb36704f698de5bac/a.md",
		under + "/o/r/tree/b12c2a6a0834a5b8c12b1c0eb36704f698de5bac",
		under + "/o/r/blob/b12c2a6/a.md",
		under + "/o/r/blob/B12C2A6/a.md",
		under + "/o/r/commit/b12c2a6",
		under + "/o/r/commit/v1.0.0",
		under + "/o/r/commit/4b825dc",
	}
	answered := []string{
		under + "/o/r/blob/v1.0.0/a.md",
		under + "/o/r/blob/cafe/a.md",
		under + "/o/r/commit/cafe",
	}

	code, reported := program(t, linking(t, quick, append(slices.Clone(pages), answered...)...), site.env())
	if code != 1 || len(reported) != len(pages)+len(answered) {
		t.Fatalf("status %d, %d links: %+v", code, len(reported), reported)
	}

	for _, link := range pages {
		got := reported[link]
		if got.Answer != "dead" || !strings.HasPrefix(got.Detail, "404 Not Found (GitHub's API: no such ") ||
			len(got.Asked) != 2 || got.Asked[1].URL != link {
			t.Errorf("%s: %+v", link, got)
		}
	}

	for _, link := range answered {
		if got := reported[link]; got.Answer != "alive" || len(got.Asked) != 1 {
			t.Errorf("%s: %+v", link, got)
		}
	}

	if asked := site.paged(); len(asked) != len(pages) {
		t.Errorf("pages asked: %+v", asked)
	}
}

// When the API cannot say whether a tag is where a commit goes, it has not
// said that the link is alive: the error is the link's own, and a link the
// reply has no object for is still dead, the reply being whole.
func TestAnErrorWhereATagIsAskedForIsTheLinks(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{
		"o/r":                           there,
		`o/r object(expression: "abc")`: commit,
		`o/r ref(qualifiedName: "refs/tags/abc")`: "SERVICE_UNAVAILABLE",
		`o/r object(expression: "cafe:a.md")`:     there,
		`o/r object(expression: "cafe")`:          forbidden,
	})
	under := site.pages.URL

	code, report := askedWith(t, linking(t, quick,
		under+"/o/r/commit/abc",
		under+"/o/r/blob/cafe/a.md",
		under+"/o/r/issues/9",
	), site.env())

	said := "GitHub's API: "
	twice := func(what string) string { return what + " at HH:MM:SS, " + what + " at HH:MM:SS\n" }

	same(t, report, ""+
		"README.md:1: "+under+"/o/r/commit/abc: unanswered: "+
		twice(said+`SERVICE_UNAVAILABLE o/r ref(qualifiedName: "refs/tags/abc")`)+
		"README.md:3: "+under+"/o/r/blob/cafe/a.md: refused: "+said+"FORBIDDEN o/r object(expression: \"cafe\")\n"+
		"README.md:5: "+under+"/o/r/issues/9: dead: 404 Not Found ("+said+"no such issue or pull request)\n\n"+
		counted(3, 3, 0, 1, 1, 1))

	if code != 1 || len(site.paged()) != 1 {
		t.Fatalf("status %d, pages asked: %+v", code, site.paged())
	}
}

// The page is what a reader gets: a link the API calls dead is asked as a
// page, and the page's answer is the link's. GitHub has pages of its own
// with the shape of a repository's address, and its pages follow a branch
// that was renamed, of which the API knows nothing.
func TestALinkTheAPICallsDeadIsAskedAsAPage(t *testing.T) {
	t.Parallel()

	for _, page := range []int{http.StatusOK, http.StatusNotFound, http.StatusServiceUnavailable} {
		t.Run(strconv.Itoa(page), func(t *testing.T) {
			t.Parallel()

			site := hub(t, map[string]string{"o/r": there, `o/r object(expression: "main:a.md")`: there})
			site.page = page
			site.moved = map[string]string{"/o/r/blob/master/a.md": "/o/r/blob/main/a.md"}

			under := site.pages.URL
			own, renamed, gone := under+"/apps/renovate", under+"/o/r/blob/master/a.md", under+"/o/r/commit/abc"

			code, reported := program(t, linking(t, quick, own, renamed, gone, under+"/o/r/blob/main/a.md"), site.env())

			want, detail, requests := "alive", "", 2

			switch page {
			case http.StatusNotFound:
				want, detail = "dead", "404 Not Found ("
			case http.StatusServiceUnavailable:
				want, detail, requests = "unanswered", "GitHub's API: ", 3
			}

			for _, link := range []string{own, gone} {
				got := reported[link]
				if got.Answer != want || !strings.HasPrefix(got.Detail, detail) || len(got.Asked) != requests ||
					got.Asked[0].URL != site.api.URL+"/graphql" || got.Asked[1].URL != link ||
					got.Asked[1].Status != page {
					t.Errorf("%s: %+v", link, got)
				}
			}

			// The page of the renamed branch sends the reader on, to a page
			// that is asked as any page is.
			moved := reported[renamed]
			if moved.Answer != want || len(moved.Asked) != 2*requests-1 || moved.Asked[1].Status != http.StatusFound ||
				moved.Asked[2].URL != under+"/o/r/blob/main/a.md" {
				t.Errorf("%+v", moved)
			}

			if code != min(page/http.StatusNotFound, 1) {
				t.Errorf("status %d", code)
			}

			for _, asked := range site.paged() {
				if asked.authorization != "" || asked.path == "/o/r/blob/main/a.md" && len(moved.Asked) == 0 {
					t.Errorf("%+v", asked)
				}
			}

			// The link the API has the object of gets no page.
			if has := reported[under+"/o/r/blob/main/a.md"]; has.Answer != "alive" || len(has.Asked) != 1 {
				t.Errorf("%+v", has)
			}
		})
	}
}

// Where the page gives no answer, the report says what each said.
func TestAPageThatDoesNotAnswerForALinkTheAPICallsDead(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there})
	site.page = http.StatusServiceUnavailable
	link := site.pages.URL + "/o/r/releases/tag/v9"

	code, report := askedWith(t, linking(t, quick, link), site.env())

	same(t, report, "README.md:1: "+link+": unanswered: GitHub's API: no such tag at HH:MM:SS, "+
		"503 at HH:MM:SS, 503 at HH:MM:SS\n\n"+counted(1, 1, 0, 0, 0, 1))

	if code != 1 || len(site.posted()) != 1 {
		t.Fatalf("status %d, %d requests to the API", code, len(site.posted()))
	}
}

// Where the page refuses, the detail is the page's alone.
func TestAPageThatRefusesALinkTheAPICallsDead(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there})
	site.page = http.StatusForbidden
	link := site.pages.URL + "/o/r/releases/tag/v9"

	code, report := askedWith(t, linking(t, quick, link), site.env())

	same(t, report, "README.md:1: "+link+": refused: 403 Forbidden\n\n"+counted(1, 1, 0, 0, 1, 0))

	if code != 1 || len(site.posted()) != 1 || len(site.paged()) != 1 {
		t.Fatalf("status %d, %d requests to the API, pages asked: %+v", code, len(site.posted()), site.paged())
	}
}

// A request the end of the run comes before is not made: its links are not
// asked, of the API or as pages, and the links of the request before it are
// not asked a second time.
func TestARequestToTheAPIThatTheEndComesBefore(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there})
	site.instead = answering(1, http.StatusForbidden,
		func() map[string]string { return map[string]string{"retry-after": "60"} }, `{"message": "slow down"}`)

	var links []string

	for number := 1; number <= 101; number++ {
		links = append(links, site.pages.URL+"/o/r/issues/"+strconv.Itoa(number))
	}

	settings := quick + "[host.\"127.0.0.1\"]\nparallel = 1\n"

	code, reported := program(t, linking(t, settings, links...), site.env(), "-patience", "2s")
	if code != 1 || len(reported) != len(links) {
		t.Fatalf("status %d, %d links", code, len(reported))
	}

	asked := 0

	for _, link := range reported {
		const first = "403 from GitHub's API: slow down at HH:MM:SS, no second request before the patience was spent"

		detail := timeless(link.Detail)
		if link.Answer != "unanswered" || len(link.Asked) > 1 ||
			len(link.Asked) == 1 && detail != first ||
			len(link.Asked) == 0 && detail != "no request before the patience was spent" {
			t.Fatalf("%+v", link)
		}

		asked += len(link.Asked)
	}

	// The links of the one request the API got: a hundred, or the one more.
	if posts := site.posted(); len(posts) != 1 || asked != 100 && asked != 1 || len(site.paged()) != 0 {
		t.Fatalf("%d requests to the API, %d noted, pages asked: %+v", len(posts), asked, site.paged())
	}
}

// One request carries a hundred links at most.
func TestARequestCarriesAHundredLinks(t *testing.T) {
	t.Parallel()

	has := map[string]string{"o/r": there}
	site := hub(t, has)

	var links []string

	for number := 1; number <= 101; number++ {
		has["o/r issueOrPullRequest(number: "+strconv.Itoa(number)+")"] = there
		links = append(links, site.pages.URL+"/o/r/issues/"+strconv.Itoa(number))
	}

	code, reported := program(t, linking(t, quick, links...), site.env())
	if code != 0 || len(reported) != len(links) {
		t.Fatalf("status %d, %d links", code, len(reported))
	}

	var carried []int

	for _, post := range site.posted() {
		carried = append(carried, strings.Count(post.query, "issueOrPullRequest"))
	}

	slices.Sort(carried)

	if !slices.Equal(carried, []int{1, 100}) {
		t.Fatalf("the requests carried %v links", carried)
	}
}

// answering answers the nth request to the API, or each when nth is 0, with
// a status, the headers it has when the request comes, and a body.
func answering(nth, code int, header func() map[string]string, body string) func(int, http.ResponseWriter) bool {
	return func(got int, w http.ResponseWriter) bool {
		if nth != 0 && got != nth {
			return false
		}

		if header != nil {
			for name, value := range header() {
				w.Header().Set(name, value)
			}
		}

		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)

		return true
	}
}

// A 401 ends the asking of the API: the detail says so, nothing is asked
// again, no other request goes to the API, every other link is asked, and
// the run ends with status 2. The token is not printed.
func TestATokenGitHubRejects(t *testing.T) {
	t.Parallel()

	other := serve(t, byPath)
	site := hub(t, nil)
	site.instead = answering(0, http.StatusUnauthorized, nil, `{"message": "Bad credentials", "status": "401"}`)

	var links []string

	for number := 1; number <= 101; number++ {
		links = append(links, site.pages.URL+"/o/r/issues/"+strconv.Itoa(number))
	}

	// Nothing waits for `again`: a link the 401 left is not one to ask again.
	settings := "again = \"1m\"\n[host.\"127.0.0.1\"]\nparallel = 1\n"
	dir := linking(t, settings, append(links, other.URL+"/200", other.URL+"/404")...)

	code, report, stderr := start(t, dir, site.env(), "-format", "json", "-patience", "10s").ended(t)

	same(t, stderr, "anchorite: GitHub rejected the token\n")

	if code != 2 || strings.Contains(report+stderr, token) {
		t.Fatalf("status %d, report:\n%s", code, report)
	}

	var document struct {
		Links []reported `json:"links"`
	}

	if err := json.Unmarshal([]byte(report), &document); err != nil {
		t.Fatal(err)
	}

	asked := 0

	for _, link := range document.Links {
		switch link.Link {
		case other.URL + "/200":
			if link.Answer != "alive" {
				t.Errorf("%+v", link)
			}
		case other.URL + "/404":
			if link.Answer != "dead" {
				t.Errorf("%+v", link)
			}
		default:
			if link.Answer != "unanswered" || link.Detail != "GitHub rejected the token" || link.Outcome != "held" {
				t.Errorf("%+v", link)
			}

			asked += len(link.Asked)
		}
	}

	// The links of the one request the API got: a hundred, or the one more.
	if posts := site.posted(); len(posts) != 1 || asked != 100 && asked != 1 || len(site.paged()) != 0 {
		t.Fatalf("%d requests to the API, %d noted, pages asked: %+v", len(posts), asked, site.paged())
	}
}

// A reply that is no answer says how long the API is paused: until
// `x-ratelimit-reset` when the allowance is spent, for `retry-after`, and
// for `again` after a 200 with no data, a 403 or a 429 that says nothing.
// The second request, to another hundred links, waits for it. After any
// other reply nothing waits.
func TestTheAPIIsPausedAsAnyHostIs(t *testing.T) {
	t.Parallel()

	const noData = `{"data": null, "errors": [{"type": "RATE_LIMITED", "message": "slow down"}]}`

	for name, limit := range map[string]struct {
		code   int
		header func() map[string]string
		body   string
		// least is the least time between the two requests, and most the
		// most when there is one.
		least, most time.Duration
		detail      string
		// again is the run's, when it is not two seconds.
		again time.Duration
	}{
		"the allowance is spent": {
			code: http.StatusOK, body: noData, least: time.Second,
			header: func() map[string]string {
				return map[string]string{
					"x-ratelimit-remaining": "0",
					"x-ratelimit-reset":     strconv.FormatInt(time.Now().Add(2*time.Second).Unix(), 10),
				}
			},
			detail: "200 from GitHub's API: slow down",
		},
		"the allowance is spent, on a 403": {
			code: http.StatusForbidden, body: `{"message": "API rate limit exceeded"}`, least: time.Second,
			header: func() map[string]string {
				return map[string]string{
					"x-ratelimit-remaining": "0",
					"x-ratelimit-reset":     strconv.FormatInt(time.Now().Add(2*time.Second).Unix(), 10),
				}
			},
			detail: "403 from GitHub's API: API rate limit exceeded",
		},
		"the allowance is spent, on a 429, with a longer again": {
			code: http.StatusTooManyRequests, least: time.Second, most: 3 * time.Second, again: 4 * time.Second,
			header: func() map[string]string {
				return map[string]string{
					"x-ratelimit-remaining": "0",
					"x-ratelimit-reset":     strconv.FormatInt(time.Now().Add(2*time.Second).Unix(), 10),
				}
			},
			detail: "429 from GitHub's API",
		},
		"retry-after": {
			code: http.StatusForbidden, body: `{"message": "secondary rate limit"}`, least: time.Second,
			header: func() map[string]string { return map[string]string{"retry-after": "1"} },
			detail: "403 from GitHub's API: secondary rate limit",
		},
		"a 200 with no data": {
			code: http.StatusOK, body: noData, least: 2 * time.Second,
			detail: "200 from GitHub's API: slow down",
		},
		"a 200 that is not the API's": {
			code: http.StatusOK, body: "<html>", least: 2 * time.Second, detail: "200 from GitHub's API",
		},
		"a 403": {
			code: http.StatusForbidden, body: `{"message": "no"}`, least: 2 * time.Second,
			detail: "403 from GitHub's API: no",
		},
		"a 429": {
			code: http.StatusTooManyRequests, least: 2 * time.Second, detail: "429 from GitHub's API",
		},
		"a 502": {
			code: http.StatusBadGateway, body: `{"message": "Bad Gateway"}`, most: time.Second,
			detail: "502 from GitHub's API: Bad Gateway",
		},
		"a 404": {
			code: http.StatusNotFound, body: `{"message": "Not Found"}`, most: time.Second,
			detail: "404 from GitHub's API: Not Found",
		},
		"a redirect": {
			code: http.StatusFound, most: time.Second, detail: "302 from GitHub's API",
			header: func() map[string]string { return map[string]string{"Location": "/elsewhere"} },
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			has := map[string]string{"o/r": there}
			site := hub(t, has)

			site.instead = answering(1, limit.code, limit.header, limit.body)

			var links []string

			for number := 1; number <= 101; number++ {
				has["o/r issueOrPullRequest(number: "+strconv.Itoa(number)+")"] = there
				links = append(links, site.pages.URL+"/o/r/issues/"+strconv.Itoa(number))
			}

			again := 2 * time.Second
			if limit.again != 0 {
				again = limit.again
			}

			settings := "again = \"" + again.String() + "\"\n[host.\"127.0.0.1\"]\nparallel = 1\n"

			code, reported := program(t, linking(t, settings, links...), site.env())
			if code != 0 || len(reported) != len(links) {
				t.Fatalf("status %d, %d links", code, len(reported))
			}

			posts := site.posted()
			if len(posts) != 3 || len(site.paged()) != 0 {
				t.Fatalf("%d requests to the API, pages asked: %+v", len(posts), site.paged())
			}

			between := posts[1].at.Sub(posts[0].at)
			// A reset is a whole second, and the wait may be a second short.
			if between < limit.least-50*time.Millisecond || limit.most != 0 && between > limit.most {
				t.Fatalf("the second request came %s after the first", between)
			}

			var left time.Time

			twice := 0

			for _, link := range reported {
				if link.Answer != "alive" {
					t.Fatalf("%+v", link)
				}

				if len(link.Asked) == 2 {
					twice++

					if link.Asked[0].Status != limit.code {
						t.Fatalf("%+v", link)
					}

					left = link.Asked[0].At
				}
			}

			if twice != 100 && twice != 1 {
				t.Fatalf("%d links were asked twice", twice)
			}

			// The links of the first request are asked again `again` after
			// it left, and no sooner. The API sees a request later than it
			// left, by a time that nothing bounds: only the run says when the
			// first left, to the second, which is why `again` is two.
			if posts[2].at.Before(left.Add(again)) {
				t.Fatalf("the first request left at %s, and the third came at %s", left, posts[2].at)
			}
		})
	}
}

// A request with no answer leaves its links unanswered, with the API's
// message when it sent one, and they are asked again, once.
func TestAReplyThatIsNoAnswerLeavesItsLinksUnanswered(t *testing.T) {
	t.Parallel()

	for name, reply := range map[string]struct {
		code         int
		body, detail string
	}{
		"a 500": {http.StatusInternalServerError, `{"message": "it broke"}`, "500 from GitHub's API: it broke"},
		"a 500 with a data": {
			http.StatusInternalServerError,
			`{"data": {"r0": {"__typename": "Repository", "l0s0": {"__typename": "Issue"}}}}`,
			"500 from GitHub's API",
		},
		"no data":        {http.StatusOK, `{"errors": [{"message": "Parse error on \"x\""}]}`, "200 from GitHub's API: Parse error on \"x\""},
		"a null data":    {http.StatusOK, `{"data": null}`, "200 from GitHub's API"},
		"another body":   {http.StatusOK, `it works`, "200 from GitHub's API"},
		"a data of text": {http.StatusOK, `{"data": "yes"}`, "200 from GitHub's API"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			site := hub(t, nil)
			site.instead = answering(0, reply.code, nil, reply.body)
			link := site.pages.URL + "/o/r/issues/1"

			code, report := askedWith(t, linking(t, quick, link), site.env())

			same(t, report, "README.md:1: "+link+": unanswered: "+reply.detail+" at HH:MM:SS, "+
				reply.detail+" at HH:MM:SS\n\n"+counted(1, 1, 0, 0, 0, 1))

			if code != 1 || len(site.posted()) != 2 || len(site.paged()) != 0 {
				t.Fatalf("status %d, %d requests to the API", code, len(site.posted()))
			}
		})
	}
}

// An error whose path leads to nothing that was asked is no link's: the
// reply is not whole, and a link it has no object for is unanswered, not
// dead. A link it has the object for is alive.
func TestAnErrorThatIsNoLinksLeavesANullUnanswered(t *testing.T) {
	t.Parallel()

	for name, stray := range map[string]string{
		"no path":      `{"type": "SERVICE_UNAVAILABLE", "message": "try later"}`,
		"another path": `{"type": "NOT_FOUND", "path": ["r7", "l0s0"], "message": "try later"}`,
		"a number":     `{"type": "NOT_FOUND", "path": [0], "message": "try later"}`,
		"no message":   `{"type": "SERVICE_UNAVAILABLE"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			site := hub(t, nil)
			site.instead = answering(0, http.StatusOK, nil, `{"data": {"r0": {"__typename": "Repository", `+
				`"l0s0": null, "l1s0": {"__typename": "Issue"}}}, "errors": [`+stray+`]}`)
			under := site.pages.URL

			code, report := askedWith(t, linking(t, quick, under+"/o/r/issues/1", under+"/o/r/issues/2"), site.env())

			// An error with no message is told by its type.
			said := "GitHub's API: try later"
			if name == "no message" {
				said = "GitHub's API: SERVICE_UNAVAILABLE"
			}

			same(t, report, "README.md:1: "+under+"/o/r/issues/1: unanswered: "+said+" at HH:MM:SS, "+
				said+" at HH:MM:SS\n\n"+counted(2, 2, 1, 0, 0, 1))

			if code != 1 || len(site.posted()) != 2 {
				t.Fatalf("status %d, %d requests to the API", code, len(site.posted()))
			}
		})
	}
}

// The API is a host: a request to it that gets no reply within `timeout`
// says so, as any request does.
func TestTheAPIThatDoesNotReply(t *testing.T) {
	t.Parallel()

	site := hub(t, nil)
	site.instead = func(_ int, _ http.ResponseWriter) bool {
		time.Sleep(2 * time.Second)

		return true
	}
	link := site.pages.URL + "/o/r"

	code, report := askedWith(t, linking(t, "again = \"20ms\"\ntimeout = \"100ms\"\n", link), site.env())

	same(t, report, "README.md:1: "+link+": unanswered: no reply within 100ms at HH:MM:SS, "+
		"no reply within 100ms at HH:MM:SS\n\n"+counted(1, 1, 0, 0, 0, 1))

	if code != 1 {
		t.Fatalf("status %d", code)
	}
}

// The API does not send a run elsewhere: a redirect is no answer, and the
// token does not follow it.
func TestARedirectOfTheAPIIsNotFollowed(t *testing.T) {
	t.Parallel()

	other := serve(t, always(http.StatusOK))
	site := hub(t, nil)
	site.instead = answering(0, http.StatusTemporaryRedirect,
		func() map[string]string { return map[string]string{"Location": other.URL + "/graphql"} }, "")
	link := site.pages.URL + "/o/r"

	code, report := askedWith(t, linking(t, quick, link), site.env())

	same(t, report, "README.md:1: "+link+": unanswered: 307 from GitHub's API at HH:MM:SS, "+
		"307 from GitHub's API at HH:MM:SS\n\n"+counted(1, 1, 0, 0, 0, 1))

	if code != 1 || len(other.hits()) != 0 {
		t.Fatalf("status %d, the other host was asked: %+v", code, other.hits())
	}
}

// Without a token a link to GitHub is a web target, and anchorite says so
// once, whatever the number of links.
func TestWithoutATokenGitHubIsAskedForItsPages(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there})
	site.page = http.StatusOK
	under := site.pages.URL

	dir := linking(t, quick, under+"/o/r", under+"/o/r/issues/1", under+"/o/r/pull/7/files")

	code, report, stderr := start(t, dir, append(site.env(), "GH_TOKEN=")).ended(t)

	same(t, report, counted(3, 3, 3, 0, 0, 0))
	same(t, stderr, "anchorite: GH_TOKEN is not set: links to GitHub are asked as pages\n")

	if code != 0 || len(site.posted()) != 0 || len(site.paged()) != 3 {
		t.Fatalf("status %d, %d requests to the API, %d pages", code, len(site.posted()), len(site.paged()))
	}

	// A tree with no link the API answers for has nothing to be told.
	code, report, stderr = start(
		t,
		linking(t, quick, under+"/o/r/pull/7/files"),
		append(site.env(), "GH_TOKEN="),
	).ended(t)
	if code != 0 || stderr != "" {
		t.Fatalf("status %d, standard error %q, report:\n%s", code, stderr, report)
	}
}

// The token goes over https, or to a loopback address, and to nothing else:
// an API address a network would carry it to in the clear is an error, and
// so is a variable that holds no address. The links are then asked as pages.
func TestTheTokenIsNotSentInTheClear(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there})
	site.page = http.StatusOK
	link := site.pages.URL + "/o/r"

	for _, wrong := range []struct{ variable, value, why string }{
		{"GITHUB_GRAPHQL_URL", "http://api.farcloser.world/graphql", "the API is asked over https only, or at a loopback address"},
		{"GITHUB_GRAPHQL_URL", "http://localhost.farcloser.world:1/graphql", "the API is asked over https only, or at a loopback address"},
		{"GITHUB_GRAPHQL_URL", "api.farcloser.world/graphql", "no address"},
		{"GITHUB_GRAPHQL_URL", "ftp://api.farcloser.world/graphql", "no address"},
		{"GITHUB_GRAPHQL_URL", "https://", "no address"},
		{"GITHUB_SERVER_URL", "farcloser.world", "no address"},
		{"GITHUB_SERVER_URL", "file:///o/r", "no address"},
		{"GITHUB_SERVER_URL", "https://", "no address"},
		{"GITHUB_SERVER_URL", "ftp://farcloser.world", "no address"},
	} {
		code, report, stderr := start(
			t,
			linking(t, quick, link),
			append(site.env(), wrong.variable+"="+wrong.value),
		).ended(t)

		same(t, stderr, "anchorite: "+wrong.variable+" "+wrong.value+": "+wrong.why+"\n")

		if code != 2 ||
			!strings.HasSuffix(report, counted(1, 1, 1, 0, 0, 0)) && wrong.variable == "GITHUB_GRAPHQL_URL" {
			t.Fatalf("%s: status %d, report:\n%s", wrong.value, code, report)
		}
	}

	if posts := site.posted(); len(posts) != 0 {
		t.Fatalf("the API was asked: %+v", posts)
	}

	// An address is wrong whether or not the run has a token.
	code, _, stderr := start(
		t,
		linking(t, quick, link),
		append(site.env(), "GH_TOKEN=", "GITHUB_GRAPHQL_URL=http://api.farcloser.world/graphql"),
	).ended(t)

	same(t, stderr, "anchorite: GITHUB_GRAPHQL_URL http://api.farcloser.world/graphql: "+
		"the API is asked over https only, or at a loopback address\n")

	if code != 2 {
		t.Fatalf("status %d", code)
	}
}

// A token that holds a space or a control character is none: a line feed at
// its end is how a file's last line is pasted. No request carries it, and a
// run that sent none would end as one that had asked.
func TestATokenThatIsNoneIsNotSent(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there})
	site.page = http.StatusForbidden
	link := site.pages.URL + "/o/r"

	for _, wrong := range []string{
		token + "\n", token + "\r\n", " " + token, token + " " + token, token + "\t", token + "\x7f", token + "\u00a0",
	} {
		dir := linking(t, quick, link)
		base := committed(t, dir)

		code, report, stderr := start(t, dir, append(site.env(), "GH_TOKEN="+wrong), "-base", base).ended(t)

		same(t, stderr, "anchorite: GH_TOKEN holds a space or a control character: it is no token, and is not sent\n")
		same(t, report, "README.md:1: "+link+": refused: 403 Forbidden\n"+
			"    let through: "+base+" has this link already\n\n"+
			"1 link in 1 file, 1 distinct: 0 alive, 0 dead, 1 refused, 0 unanswered, 0 excluded, 0 not asked\n"+
			"0 held, 1 let through\n")

		if code != 2 {
			t.Fatalf("%q: status %d", wrong, code)
		}
	}

	if posts := site.posted(); len(posts) != 0 {
		t.Fatalf("the API was asked: %+v", posts)
	}

	for _, page := range site.paged() {
		if page.authorization != "" {
			t.Errorf("%s was sent %q", page.path, page.authorization)
		}
	}
}

// The addresses default to GitHub's own, and the address of the pages is
// read as a browser reads one: in any case, with or without a slash at its
// end.
func TestWhereGitHubIs(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there})

	// The default: the link is GitHub's, and the API is the test's.
	dir := linking(t, quick, "https://github.com/o/r", "https://GitHub.com/o/r?tab=readme")

	code, reported := program(t, dir, append(site.env(), "GITHUB_SERVER_URL="))
	if code != 0 || len(reported) != 2 || len(site.posted()) != 1 {
		t.Fatalf("status %d, %+v, %d requests to the API", code, reported, len(site.posted()))
	}

	pages, err := url.Parse(site.pages.URL)
	if err != nil {
		t.Fatal(err)
	}

	// A name has a case, and an address in numbers has none.
	under := "http://localhost:" + pages.Port()
	env := append(site.env(), "GITHUB_SERVER_URL="+strings.ToUpper(under)+"/")

	code, reported = program(t, linking(t, quick, under+"/o/r"), env)
	if code != 0 || len(reported) != 1 || len(site.posted()) != 2 || len(site.paged()) != 0 {
		t.Fatalf("status %d, %+v, %d requests to the API", code, reported, len(site.posted()))
	}
}

// A link the API is asked about is one of the run's links to the rule of the
// names: its first attempt is the request to the API, and the page it may be
// asked as afterwards is no first attempt of anything.
func TestALinkOfTheAPIAndANameThatDoesNotExist(t *testing.T) {
	t.Parallel()

	const nowhere = "http://anchorite.invalid/"

	// A proxy would answer for the name in the resolver's place.
	direct := []string{"NO_PROXY=*", "no_proxy=*"}
	settings := "again = \"20ms\"\ntimeout = \"3s\"\n"

	// Once the API has answered, no first attempt is left that could show
	// that the resolver gives names their addresses: the name is asked again.
	t.Run("the request to the API is a first attempt", func(t *testing.T) {
		t.Parallel()

		site := hub(t, map[string]string{"o/r": there})
		host := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, nowhere, http.StatusFound)
		})

		dir := linking(t, settings, site.pages.URL+"/o/r", host.URL+"/moved")

		code, links := program(t, dir, append(site.env(), direct...), "-patience", "10s")
		if got := links[host.URL+"/moved"]; code != 1 || got.Answer != "unanswered" || len(got.Asked) != 4 {
			t.Fatalf("status %d, %+v", code, got)
		}
	})

	// The page of a link the API calls dead is asked while another link's
	// first attempt is not over: the name waits for that one, which shows
	// that the resolver gives names their addresses.
	t.Run("the page of a link the API calls dead is not one", func(t *testing.T) {
		t.Parallel()

		_, err := net.DefaultResolver.LookupHost(t.Context(), "anchorite.invalid")
		if failed, is := errors.AsType[*net.DNSError](err); !is || !failed.IsNotFound {
			t.Skipf("no resolver here that says a name does not exist: %v", err)
		}

		site := hub(t, map[string]string{"o/r": there})

		var local string

		host := serve(t, func(_ int, w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/moved":
				http.Redirect(w, r, nowhere, http.StatusFound)
			case "/slow":
				time.Sleep(time.Second)
				// The resolver is asked for localhost, and gives its address.
				http.Redirect(w, r, local+"/there", http.StatusFound)
			}
		})

		named, err := url.Parse(host.URL)
		if err != nil {
			t.Fatal(err)
		}

		local = "http://localhost:" + named.Port()
		gone := site.pages.URL + "/o/r/issues/1"

		code, links := program(
			t,
			linking(t, settings, gone, host.URL+"/moved", host.URL+"/slow"),
			append(site.env(), direct...),
		)

		if got := links[gone]; got.Answer != "dead" || len(got.Asked) != 2 {
			t.Fatalf("%+v", got)
		}

		if got := links[host.URL+"/slow"]; got.Answer != "alive" {
			t.Fatalf("%+v", got)
		}

		got := links[host.URL+"/moved"]
		if code != 1 || got.Answer != "dead" || got.Detail != "the name anchorite.invalid does not exist" ||
			len(host.to("/moved")) != 1 {
			t.Fatalf("status %d, %+v, and the host was asked %+v", code, got, host.hits())
		}
	})
}

// -offline asks no host, and the API is one.
func TestOfflineAsksNoAPI(t *testing.T) {
	t.Parallel()

	site := hub(t, nil)

	code, report := askedWith(t, linking(t, quick, site.pages.URL+"/o/r"), site.env(), "-offline")

	same(t, report, "1 link in 1 file, 1 distinct: 0 alive, 0 dead, 0 refused, 0 unanswered, 0 excluded, "+
		"0 not asked, 1 skipped\n0 held, 0 let through\n")

	if code != 0 || len(site.posted()) != 0 || len(site.paged()) != 0 {
		t.Fatalf("status %d, %d requests to the API", code, len(site.posted()))
	}
}

// An excluded link is not asked of the API either, and a link the base has
// that the API refuses is let through.
func TestAGitHubLinkIsJudgedAsAnyLink(t *testing.T) {
	t.Parallel()

	site := hub(t, map[string]string{"o/r": there, "o/r issueOrPullRequest(number: 2)": forbidden})
	under := site.pages.URL

	settings := quick + "exclude = ['/issues/1$']\n"
	dir := linking(t, settings, under+"/o/r/issues/1", under+"/o/r/issues/2")
	base := committed(t, dir)

	code, report := askedWith(t, dir, site.env(), "-base", base)

	same(t, report, "README.md:3: "+under+"/o/r/issues/2: refused: "+
		"GitHub's API: FORBIDDEN o/r issueOrPullRequest(number: 2)\n"+
		"    let through: "+base+" has this link already\n\n"+
		"2 links in 1 file, 2 distinct: 0 alive, 0 dead, 1 refused, 0 unanswered, 1 excluded, 0 not asked\n"+
		"0 held, 1 let through\n")

	if code != 0 || strings.Contains(fmt.Sprint(site.posted()), "number: 1)") {
		t.Fatalf("status %d, the API was asked: %+v", code, site.posted())
	}
}
