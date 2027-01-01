# anchorite: design

anchorite checks the links in a repository's Markdown and HTML. Of each link it says one of
four things, and never folds two together: the link is alive, the link is dead, the host
refused this caller, or nobody answered. It is built to run in CI, where the difference
between a dead link and a host that did not answer decides whether a pull request fails.

Use case, fact and decision numbers are stable: the code refers to them.

## Why

Links die silently. A page moves, a repository is renamed, a host goes away, and the
document that points there reads as it did the day before. The only way to know is to ask,
and the answer is the web's: it changes without a push. So the question is asked by a
machine, on every change and on a schedule, in CI, where a failed check stops a pull
request.

Asking a link has four answers. The **answer** is what was learnt about the link; the
**outcome** is what the run does with it. These words are used with this meaning in the
rest of the document, in the reports and in the code:

| Answer | What was learnt | Outcome |
|---|---|---|
| **alive** | The host served the page, or the tree has the file. | None. |
| **dead** | The host answered and did not serve the page, or no host has that name, or the tree lacks the file, or the link cannot be followed: it does not parse, it leaves the tree, or it redirects without end. | The link is **held**: the run fails. |
| **refused** | The host answered that this caller may not see the page: a `401` or a `403`. Nothing was learnt about the page. | The link is held, unless the run was given a base that has the link already: then it is **let through**, by name. It gets no second request: who asks does not change in a minute. |
| **unanswered** | Nobody said anything about the page: no connection, no reply in time, a server error, or a rate limit: the host saying this caller asks too fast. | The link is asked again, once. If it is still unanswered it is held, unless the base has it: then it is let through, by name. |

Five more words:

- A link is **excluded** when a pattern in the configuration takes it out.
- A link is **not asked** when it is of a kind anchorite never asks: a `mailto:`, a
  fragment of the same document, a name reserved for examples. The words are kept for
  that kind and for nothing else.
- A link is **skipped** when the run was told to ask no host (`-offline`) and the link
  points at one.
- The **base** is a commit a run may be given: the one a pull request starts from. A link
  the base has is not one the change adds.
- The **patience** is the time a run may take.

A checker with two answers has to put the other two somewhere. Counted as alive, an
unanswered link hides rot. Counted as dead, it fails a pull request for a stranger's bad
minute. A refused link is the same choice: alive, and a page that has gone behind a login
passes for good; dead, and a host that turns robots away fails every pull request of
every repository that links it.

[limen](https://github.com/farcloser/limen) is the tool that sets up and checks our
repositories. It runs their checks in lanes, a lane being a group of checks that CI runs
as one job, and one of them asks the links: the links lane. That lane keeps a dead link
and an unanswered one apart today with [lychee](https://github.com/lycheeverse/lychee) and
a shell recipe around it (F1). lychee is a good two-answer checker, and the lane needs
more than that:

- Its exit status has two values. The recipe rebuilds the unanswered links from lychee's
  JSON report with `jq` (F1).
- It retries inside the request, a `429` and a timeout only, and sleeps there for minutes
  (F2, F5). It does not know that three links share a host.
- Its GitHub token rescues a repository's URL and nothing below it (F3), while github.com
  turns Actions runners away from file and commit pages (F4). The lane excludes the first
  and asks the second itself, through `gh`.
- What a change adds is computed outside it, by listing two trees and comparing (F1).
- Its releases carry checksums and no signature, and none is built for Windows on arm64
  (F6).

anchorite replaces both lychee and the recipe's policy: one Go binary that keeps the four
answers apart from the request to the report, on our own HTTP primitives (F7). Its consumer
is limen's links lane, in CI and on a laptop. Its reader is whoever opens the lane's log.

### Goals

1. Four answers, kept apart from the request to the report. The exit status says whether
   a link is held.
2. A host is asked politely. Every request to one host is paced, a redirect's included,
   and a rate limit pauses every link to that host, not one request.
3. A run ends on time. It has a patience, and says what it did not get an answer for.
4. A change answers for the links it adds. Given a base, a refused or an unanswered link
   that the base has already is let through.
5. A link into the tree is checked against the tree as git has it, with no network.
6. A link to GitHub is asked of GitHub's API, with a token, where the API has the answer.
7. A report a person reads in a log, with the file and line of every link, and the same
   report for a program.
8. What our other tools hold to: set up and checked by limen, tested as
   [the engineering book](https://github.com/farcloser/regula/tree/main/book) says (the built
   program, from outside, with no fake), released with signed provenance for the five
   platforms limen supports, few dependencies.

### Non-goals

- **Crawling.** anchorite reads the files of a tree. It never reads links out of a page it
  reached.
- **Fragments of web pages.** Whether `#install` exists on a remote page needs the page's
  body and that site's rule for identifiers.
- **Other schemes.** `mailto:`, `tel:`, `ftp:` and the like are listed and not asked.
- **Plain text and source code.** Nothing says where a URL ends in a text with no grammar.
  lychee reads `.txt` files today, so the 31 distinct URLs our 24 `.txt` files hold stop
  being checked (F11, F18).
- **A cache between runs.** An answer is of its minute.
- **Accepted status codes.** There is no setting that counts a `403` as alive. A link that
  cannot be checked from where the run is gets an exclusion, with its reason.
- **Links to what does not exist yet.** A link to a page that a later change or a release
  will create is dead until the page exists
  ([limen's book](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/book/mandatory-files.md?plain=1#L580)).
- **A Go API.** Everything is internal until a consumer needs a package.

## Use cases

Each is a need, with who has it. [Using it](#using-it) answers each with its command.

- **U1. Before a push, know that the tree's links hold.** A person on a laptop, on the
  whole tree or on the one file being written.
- **U2. A pull request answers only for the links it adds.** CI, on every pull request: an
  outage at a third party is not the defect of a change that brought no link to it.
- **U3. A host that is gone for good is found.** CI, on the default branch's own runs, the
  daily one included: there every link that is not alive is held, whoever added it.
- **U4. See what would be asked, without asking.** A person writing an exclusion, or
  reading why a link was or was not checked. No network.
- **U5. A link into the tree points at a file the tree has.** A person or the lint lane,
  with no network, and as GitHub will see the tree: a link that differs from the file's
  name by case works on a Mac and is dead on GitHub (F13).
- **U6. A link to GitHub is checked, although github.com turns runners away.** CI, for the
  commit, file, issue and release links our documents are full of (F4, F17).
- **U7. A link that cannot be checked from here stays out of the verdict, its reason on
  record.** A maintainer, for a page behind a login or a host that turns the runner away. And
  the day the pattern matches nothing any more, the run says so.
- **U8. A host that asks to be left alone is left alone, and the run still ends.** The
  host's operator, and whoever waits for the lane.
- **U9. A day later, read why a run held a link or let it through.** Whoever opens the
  log: what was asked, when, and what came back each time.
- **U10. A program reads the result.** A lane that annotates a pull request, or a script
  that counts.

## Using it

### Commands

```text
anchorite check [-config file]... [-base commit] [-offline] [-patience duration]
                [-format text|json] [path]...
anchorite list  [-config file]... [-format text|json] [path]...
anchorite version
```

`check` asks the links and reports. `list` reports what `check` would ask and asks nothing.
A `path` is a file or a directory of the tree, given from where the run starts or as an
absolute path; with none, the whole tree is read, wherever in it the run starts. A flag
takes one dash.

| Flag | Meaning | Default |
|---|---|---|
| `-config file` | A configuration file. Given several times, the files are merged in order. | None: anchorite looks for no file on its own. |
| `-base commit` | The commit a pull request starts from. A refused or an unanswered link does not fail the run when that commit already has the same link. A dead link fails it either way. | None: every refused and every unanswered link fails the run. |
| `-offline` | Ask no host: links into the tree are checked, and links to the web are skipped. | Off. |
| `-patience duration` | The time the run may take to ask the web. | `5m` |
| `-format text\|json` | The report's format. | `text` |

| Need | Command |
|---|---|
| U1, before a push | `anchorite check`, or `anchorite check docs/install.md` |
| U2, a pull request answers for what it adds | `anchorite check -base <commit>` |
| U3, a host gone for good | `anchorite check`, with no base, on the default branch |
| U4, see what would be asked | `anchorite list`: every link with its file and line, what it resolves to, and whether it would be asked, is excluded (by which pattern, from which file) or is not asked |
| U5, links into the tree | `anchorite check -offline` |
| U6, links to GitHub | A token in `GH_TOKEN` ([Environment](#environment)) |
| U7, a link that cannot be checked | `exclude` and `exclude_path` in a configuration file |
| U8, a host that asks to be left alone | `-patience`, and a `[host]` table for a host that needs a slower pace |
| U9, read why, a day later | The text report, which is the default |
| U10, a program reads the result | `-format json` |

### Environment

| Variable | Meaning | Default |
|---|---|---|
| `GH_TOKEN` | The token for GitHub's API. Never a flag: an argument is readable by every process. An Actions job has it only when its workflow sets it, from `github.token`. | None: GitHub links are asked as pages. |
| `GITHUB_GRAPHQL_URL` | The address of GitHub's GraphQL API. An Actions job has it. | `https://api.github.com/graphql` |
| `GITHUB_SERVER_URL` | The address GitHub's pages are under. An Actions job has it. | `https://github.com` |

### Configuration

A configuration file is TOML. When several are given, lists are joined, tables are merged,
and for a single value the later file wins. An unknown key is an error, so a misspelt one
is not silently ignored.

| Key | Meaning | Default |
|---|---|---|
| `exclude` | Links that are never asked. Each is a regular expression in Go's syntax, searched for in the link once resolved, its query and fragment included. | None. |
| `exclude_path` | Files that are never read. Each is a regular expression, searched for in the file's path from the tree's root. | None. |
| `again` | How long before an unanswered link is asked again. | `60s` |
| `timeout` | How long one request may take. | `20s` |
| `host.<name>.interval` | The least time between two requests to that host. | None. |
| `host.<name>.parallel` | The most requests to that host at once. | `2` |

`<name>` is a host's name as a link writes it, in lower case, alone or followed by a port:
`"www.gnu.org"`, `"127.0.0.1:8443"`. A name alone sets every scheme and port of that name;
each of them is still paced on its own
([Hosts and pacing](#hosts-and-pacing)). A name with a port sets that port, and wins over
the name alone.

Example:

```toml
exclude = [
  # Behind the organization's single sign-on.
  '^https://wiki\.farcloser\.world/',
]

exclude_path = [
  'internal/third_party/',
]

[host."www.gnu.org"]
interval = "2s"
parallel = 1
```

The comment above a pattern is its reason on record (U7).

Our repositories' `.lint-links.toml` files hold `exclude` and `exclude_path` and nothing
else, and every pattern in them is valid here (F12). The lane passes them with `-config`,
after limen's own baseline, the configuration limen gives every repository, and they need
no change.

### The report

The text report has one line for each place a dead, a refused or an unanswered link is
written, a second line under one that is let through, a line for each note, and two lines
that count. Alive, excluded, not asked and skipped links have no line. A control
character in a name, in a link or in a detail is written as its code, `\x1b`, here, in
what `list` prints and in what a run says on standard error: as it is, it would end the
line or reach the terminal. So is a byte that is no UTF-8. Example:

```text
docs/install.md:14: https://go.farcloser.world/gone: dead: 404 Not Found
docs/install.md:19: http://old.farcloser.world/: dead: 404 Not Found from https://www.farcloser.world/old
README.md:31: ./docs/Setup.md: dead: no such file in the tree (docs/setup.md differs by case)
README.md:36: https://wiki.farcloser.world/setup: refused: 403 Forbidden
README.md:40: https://slow.farcloser.world/guide: unanswered: 503 at 14:02:11, 503 at 14:03:13
docs/api.md:8: https://busy.farcloser.world/v2: unanswered: 429 at 14:02:10, 429 at 14:03:12
    let through: 3f0669e has this link already
docs/api.md:22: https://late.farcloser.world/v3: unanswered: no request before the patience was spent
note: exclude '^https://gone\.farcloser\.world/' matches no link (.lint-links.toml)

212 links in 37 files, 150 distinct: 136 alive, 3 dead, 1 refused, 3 unanswered, 5 excluded, 2 not asked
6 held, 1 let through
```

The first number counts the places a link is written. Every other number counts distinct
links: a dead link written in three places is one dead link and three lines. Equal links
are asked once. What follows the answer on a line is its detail, which the JSON report
has as the link's `detail`. An answer that came after a redirect names the address that
gave it. A request that had no reply says why in place of a status: `no connection`,
`no reply within 20s`, `the TLS handshake did not complete`, `the name
gone.farcloser.world does not exist`, with the transport's own words after the first and
the third, and after a redirect the address that was asked.
Under `-offline` the first counting line ends with the number of links skipped. Times are
UTC. The report is sorted by file and line, so two runs on one tree differ only where the
web did.

The JSON report holds the same for every link, alive ones included. Example, two links:

```json
{
  "schema": 1,
  "links": [
    {
      "link": "docs/Setup.md",
      "places": [{"file": "README.md", "line": 31, "written": "./docs/Setup.md"}],
      "answer": "dead",
      "detail": "no such file in the tree (docs/setup.md differs by case)",
      "outcome": "held"
    },
    {
      "link": "https://busy.farcloser.world/v2",
      "places": [{"file": "docs/api.md", "line": 8,
                  "written": "https://busy.farcloser.world/v2"}],
      "answer": "unanswered",
      "detail": "429 at 14:02:10, 429 at 14:03:12",
      "outcome": "let through",
      "asked": [
        {"at": "2026-12-24T14:02:10Z", "url": "https://busy.farcloser.world/v2",
         "status": 429, "detail": "Too Many Requests"},
        {"at": "2026-12-24T14:03:12Z", "url": "https://busy.farcloser.world/v2",
         "status": 429, "detail": "Too Many Requests"}
      ]
    }
  ],
  "notes": [{"exclude": "^https://gone\\.farcloser\\.world/", "config": ".lint-links.toml"}],
  "count": {"written": 212, "files": 37, "distinct": 150, "alive": 136, "dead": 3,
            "refused": 1, "unanswered": 3, "excluded": 5, "not_asked": 2, "skipped": 0,
            "held": 6, "let_through": 1}
}
```

`link` is the link as resolved, and each place has the link as it is `written` there.
`asked` has one entry for each request, a redirect's included, with the address it went
to, its `status`, and as its `detail` the status in words, or why there was no reply and
then no `status`. A link into the tree has none. The link's own `detail` is the text
report's. `outcome` is `held` or `let through`, and is left out of a link that needs
nothing. A link with no answer has no `answer`: it has `unasked`, which is `excluded`,
with the `pattern` and the `config` file it came from, `not asked`, with why as its
`detail`, or `skipped`.

Reports go to standard output. What anchorite has to say about itself goes to standard
error: a file it could not read, a token it was not given, that is none, or that GitHub
rejected.

### What `list` prints

`list` has one line for each place a link is written, whatever the link resolves to, a
line for each note, and one line that counts. Example:

```text
README.md:3: docs/guide.md#install: tree
README.md:4: https://go.farcloser.world/anchorite#top: web
README.md:6: mailto:someone@farcloser.world: not asked: the scheme mailto
README.md:7: https://wiki.farcloser.world/setup: excluded: '^https://wiki\.farcloser\.world/' (.lint-links.toml)
README.md:7: ../outside.md: dead: leaves the tree
note: exclude '^https://gone\.farcloser\.world/' matches no link (.lint-links.toml)

5 links in 1 file, 5 distinct: 1 web, 1 tree, 1 excluded, 1 not asked, 1 dead
```

The link on a line is the link as resolved, with its query and its fragment: the text an
`exclude` pattern is searched in. `web` and `tree` are the two kinds of target `check`
would ask ([resolve](#resolve-what-a-link-points-at)). The lines are sorted as the
report's are, and the files by their names, byte by byte, as git sorts them.

With `-format json`, each distinct link has its `kind`, its `places` with the link as each
writes it, and, when it is excluded, the `pattern` and the `config` file the pattern came
from:

```json
{
  "schema": 1,
  "links": [
    {
      "link": "https://go.farcloser.world/anchorite",
      "kind": "web",
      "places": [{"file": "README.md", "line": 4,
                  "written": "HTTPS://Go.Farcloser.World/anchorite#top"}]
    }
  ],
  "notes": [{"exclude": "^https://gone\\.farcloser\\.world/", "config": ".lint-links.toml"}],
  "count": {"written": 5, "files": 1, "distinct": 5, "web": 1, "tree": 1,
            "excluded": 1, "not_asked": 1, "dead": 1}
}
```

`list` holds nothing: its status is `0`, or `2` when the run was not complete.

### Exit status

| Status | Meaning |
|---|---|
| `0` | The run was complete, and no link is held. |
| `1` | The run was complete, and at least one link is held. |
| `2` | The run was not complete: a wrong flag, a configuration that does not parse, a base that is no commit of the repository, a path that names nothing in the tree, a file or a directory that could not be read, a token that is none or that GitHub rejected, an address of GitHub's that is none or that the token may not go to, an interrupt. What could be checked is still reported. |

## Facts the design rests on

- **F1. limen's links lane is lychee plus a policy written in shell.** The recipe is 171
  lines of bash and `jq`
  ([security.just](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/.limen/just/security.just#L33-L203)),
  with 526 lines of Go tests on it
  ([links_recipe_test.go](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/links_recipe_test.go)).
  It sorts lychee's failures into the host's answer and no answer, asks the second kind
  again a minute later, lists the links of the pull request's base with a second lychee
  walk to find what the change adds, and asks GitHub's API about commit links through
  `gh`. The policy it implements is the book's
  ([link checking](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/book/mandatory-files.md?plain=1#L523)).
- **F2. lychee retries a `429` and a timeout, and nothing else.** A `5xx` and a connection
  that fails are final
  ([limen's book, known upstream bugs](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/book/upstream.md?plain=1#L51),
  citing lychee 0.24.2's `lychee-lib/src/retry.rs`, for the statuses; the baseline's
  [comment on its retries](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/.limen/lychee.toml#L13-L21)
  for the timeout).
- **F3. lychee's GitHub token is spent on one call, `GET /repos/<owner>/<repo>`,** after a
  page has failed. It rescues a repository's URL, any URL under a private repository the
  token reads, and nothing below a public repository
  ([the same chapter](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/book/upstream.md?plain=1#L79)).
- **F4. github.com turns Actions runners away from pages it serves a laptop.** File and
  directory pages (`blob/`, `tree/`) answer `503`, commit pages `429`. limen's baseline
  excludes both from lychee for that reason
  ([lychee.toml](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/.limen/lychee.toml#L23-L48)).
- **F5. One link that answers `429` throughout costs the lane 349 seconds.** Six such
  links on three hosts hold the first pass for 481 seconds. Both were measured against
  local servers with limen's configuration, where lychee's retries sleep inside the
  request (the description of https://github.com/farcloser/limen/pull/897).
- **F6. lychee's releases carry checksums and no signature, and there is no build for
  Windows on arm64.** limen pins lychee by version and checksum; the pin says so, and
  opts out of authenticity for it
  ([hermetic.toml at v0.39.0-alpha.2](https://github.com/farcloser/limen/blob/5dfe498305683a669f71c2f2c11b83179fbfcf95/.limen/hermetic.toml#L252-L263)).
- **F7. go.farcloser.world/xhttp has the HTTP primitives, and each is a transport's:**
  - a transport
    ([`NewTransport`](https://github.com/corecloser/go-xhttp/blob/114f16be02a23900a5435e40e1ba1adcb9dbe57e/transport.go#L66))
    whose default is the strictest: `https` only, TLS 1.3 with one hybrid key exchange,
    and keys of a kind its documentation says no public authority issues. A transport
    for the public web names what it gives up: `Cleartext`, a TLS level, a key level
    ([the baseline](https://github.com/corecloser/go-xhttp/blob/114f16be02a23900a5435e40e1ba1adcb9dbe57e/doc.go#L10-L30));
  - a pace, and a number of requests at once
    ([`limit.Spaced`, `limit.Parallel`](https://github.com/corecloser/go-xhttp/blob/114f16be02a23900a5435e40e1ba1adcb9dbe57e/limit/limit.go#L18-L39)).
    "A limit is its transport's: every request through it counts, whatever its host. A
    program with a limit for each server makes a transport for each"
    ([limit's documentation](https://github.com/corecloser/go-xhttp/blob/114f16be02a23900a5435e40e1ba1adcb9dbe57e/limit/doc.go#L15-L16));
  - a client that follows redirects itself, on its one transport
    ([`NewClient`](https://github.com/corecloser/go-xhttp/blob/114f16be02a23900a5435e40e1ba1adcb9dbe57e/xhttp.go#L109-L127)),
    so a redirect to another host is paced as the first host;
  - a reader of `Retry-After`
    ([`retry.After`](https://github.com/corecloser/go-xhttp/blob/114f16be02a23900a5435e40e1ba1adcb9dbe57e/retry/retry.go#L514)).
- **F8. A Markdown link is known only from the whole document.** A line indented four
  spaces is code in one place and a nested list item in another
  ([CommonMark, indented code blocks](https://spec.commonmark.org/0.31.2/#indented-code-blocks)),
  and a reference link is one only if the document defines its label
  ([link reference definitions](https://spec.commonmark.org/0.31.2/#link-reference-definitions)).
- **F9. A server says how long to wait with `Retry-After`,** on a `503`
  ([RFC 9110, section 10.2.3](https://www.rfc-editor.org/rfc/rfc9110#section-10.2.3)) and
  on a `429` ([RFC 6585, section 4](https://www.rfc-editor.org/rfc/rfc6585#section-4)).
- **F10. GitHub's API has an hourly allowance and a second limit on speed, and the
  `GITHUB_TOKEN` of an Actions job has 1,000 an hour for each repository.** The REST API
  counts requests: 5,000 an hour for a user's token, 1,000 for the job's, and a rate
  limit is a `403` or a `429`, with `x-ratelimit-remaining: 0` and `x-ratelimit-reset`,
  or with `retry-after`
  ([rate limits for the REST API](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api)).
  The GraphQL API counts points, 5,000 and 1,000 an hour for the same two tokens, and a
  request costs one point at least. Past the allowance the status is still `200`, with
  an error and `x-ratelimit-remaining: 0`. A caller that goes too fast meets a second
  limit, a `200` or a `403` with an error: with `retry-after` it says how long to wait,
  and without it GitHub asks to "wait for at least one minute before retrying". A request
  GitHub gave up on after ten seconds is a `502` or a `504`
  ([rate limits for the GraphQL API](https://docs.github.com/en/graphql/overview/rate-limits-and-query-limits-for-the-graphql-api)).
- **F11. Our repositories hold 418 `.md` files, 33 `.html`, 24 `.txt`, and 86 `LICENSE` or
  `NOTICE` files, and no submodule.** Counted with `git ls-tree -r` on the default branch
  of 84 local clones of our six organizations, as fetched on 2026-12-24, outside
  `vendor`, `testdata`, `node_modules` and `third_party`. The `.txt` files hold 67 URLs,
  31 of them distinct, 49 in one file. None of the clones has a `.gitmodules`.
- **F12. The `.lint-links.toml` files hold two keys, and their patterns compile with Go's
  `regexp`.** On the same branches, twelve repositories have the file; the keys are
  `exclude` (ten files) and `exclude_path` (two). The 18 distinct patterns of those files
  and of limen's baseline were each compiled with `regexp.Compile` (Go 1.27.5). Three end
  in `$`.
- **F13. git's file names are case-sensitive, and the default macOS file system is not.**
  git's documentation names APFS and HFS+ among the "filesystems that are not case
  sensitive" ([`core.ignoreCase`](https://git-scm.com/docs/git-config)). A link written
  `Setup.md` opens `setup.md` on a Mac; GitHub serves the tree by git's names.
- **F14. goldmark has no dependency.** Its `go.mod` at v2.2.1 requires nothing
  ([go.mod](https://github.com/yuin/goldmark/blob/v2.2.1/go.mod)).
- **F15. GitHub resolves a Markdown link that starts with `/` from the repository's root**
  ([relative links](https://docs.github.com/en/get-started/writing-on-github/getting-started-with-writing-and-formatting-on-github/basic-writing-and-formatting-syntax#relative-links)).
- **F16. One request to GitHub's GraphQL API answers for many links, and costs one
  point.** Measured on 2026-12-24 with a user's token: a request that asked a hundred
  objects of ten repositories reported `rateLimit.cost` 1. Another, of 19 things under
  five repository names, cost 1 too, and answered each on its own:
  - a commit, a file and a directory that exist came back as an object; a commit, a
    path and a branch that do not came back `null`, and so did an issue number, with an
    error of type `NOT_FOUND` for it alone;
  - `issueOrPullRequest` answered for a pull request's number;
  - a repository that does not exist came back `null` with `NOT_FOUND`, the other
    answers intact; one that was moved (`forkcloser/go-toml`) answered under its new
    name, as its page redirects;
  - `golang/go` has the tag `go1.22.0` and no release of that name: the tag's `ref` is
    there, `release` is `null`, and the page `/releases/tag/go1.22.0` answers `200`;
  - `https://github.com/apps/renovate` is a page (`200`) that has the shape of a
    repository's address and is none.
- **F17. limen alone holds 237 distinct links to GitHub.** Listed by lychee 0.24.2
  (`--dump`) on limen at `0f689cc` with the baseline's two GitHub exclusions taken out,
  query and fragment dropped: 84 file or directory links, 4 commits, 95 issues or pull
  requests, 17 repositories, 35 Actions runs or jobs, 2 others. Today the lane asks the
  API about the 4 commits. Its workflow runs on every pull request, on every push to the
  default branch, and daily
  ([security.yaml](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/.github/workflows/security.yaml#L14-L21)).
- **F18. What lychee 0.24.2 lists differs from what a parser of Markdown and HTML finds,
  and it matches an exclusion against the whole link.** Run with `--dump` on a tree made
  for it, on 2026-12-24: it lists a URL written in a
  `.txt` file and none in a `LICENSE`; it lists every address of a `srcset`; it does
  not list `example.com`, `example.org`, nor a name under `.test` or `.invalid`; it does
  not list the `href` of a `link rel="preconnect"` or `rel="dns-prefetch"`; and of a
  link that starts with `/` it warns "Cannot resolve root-relative link" and lists
  nothing. A pattern is matched against the link with its query and fragment: with
  `--exclude 'page$'` it still lists `page#part` and `page?x=1`.
- **F19. Some names are reserved for examples and tests:** `example.com`, `example.net`,
  `example.org`, and every name under `.example`, `.test` and `.invalid`
  ([RFC 2606, sections 2 and 3](https://www.rfc-editor.org/rfc/rfc2606#section-2)).
- **F20. Our Markdown and HTML hold 805 links to a file or a directory on GitHub, and 714
  of them name a branch.** Across the clones of F11, distinct in each clone and summed:
  714 name `main` or `master`, 84 a full commit.
- **F21. Go reads its trusted root certificates from `SSL_CERT_FILE` on every system.**
  Since Go 1.27 that holds on macOS and Windows too
  ([crypto/x509](https://github.com/golang/go/blob/go1.27.5/src/crypto/x509/root.go#L137-L150)).
  Tried on 2026-12-24 on macOS, with Go 1.27.5 and xhttp v0.1.0 under `Legacy` and
  `AnyKeys`: a child process given a local server's own certificate in that variable got
  `200` over TLS 1.3, and without the variable `certificate signed by unknown authority`.
- **F22. github.com reads a bare address by cmark-gfm's rules, then links more in a pass
  whose rules are not published; goldmark's Linkify follows neither.** cmark-gfm's
  [autolink extension](https://github.com/github/cmark-gfm/blob/7fe8904ee31fa24b772ae565c4908b1394850de6/extensions/autolink.c#L38-L296)
  starts an address at `http://` or `https://` after anything but a letter, and at `www.`
  where a text starts or after a space, `*`, `_`, `~` or `(`, in both cases outside square
  brackets. It ends one at a space or a `<`, less what closes a sentence around it: a
  trailing `?`, `!`, `.`, `,`, `:`, `*`, `_`, `~`, `'` or `"`, a `)` with no `(` before
  it, a `;`, and an entity whole. A host with an underscore in either of its last two
  labels is none, unless it has more than ten dots. Rendered by GitHub's API
  (`POST /markdown`) on 2026-12-25, `cmd/anchorite/testdata/corpus/bare.md` came out with
  the 39 addresses these rules give it. Two things the source does not say: GitHub does
  not link `ftp://`, which the source lists; and it links more, with other ends: an
  address inside square brackets, a `www.` after any punctuation, an address in the text
  of an HTML block among them. goldmark v1.8.8's Linkify
  starts an address only after a space, `*`, `_`, `~` or `(`, wants a host that ends in a
  dot and lower-case letters, ends one at a `|` or at a letter outside ASCII, and keeps a
  trailing `;`, `'` or `"`: it read eight addresses of limen's book with the `;` that
  follows them. v2.2.1's, run on `bare.md` on 2026-12-26, reads 30 of the 39 and eleven
  others: it starts none after `"`, `'`, `=` or `:`, nor at a scheme in capitals, takes
  a host with an underscore in its last labels, links `ftp://`, and keeps the `;`.
  Rendered the same way on 2026-12-26, `www.md` and the last rows of `markdown.md`:
  what comes before `www.` is the byte before it, whatever wrote it, so that a `*` a
  backslash escapes starts an address and the end of a code span, a link, an image, an
  autolink or inline HTML starts none; a destination has its entities read, then its
  backslashes, so that `\&amp;` is `&`, and a backslash before what is no punctuation
  is itself; an autolink between angle brackets has its
  entities read and keeps its backslashes; a bare address keeps both. An entity is read
  once: `&#38;amp;` is `&amp;` in a destination, in a reference and between angle
  brackets.
- **F23. On our clones, `anchorite list` and `lychee --dump` differ in six ways, each a
  rule of this document.** Run on 2026-12-25 on 80 local clones of our six organizations,
  as they were checked out and anchorite's own without its `testdata`, lychee 0.24.2 with
  `--dump --hidden --include-mail` and no exclusion, each link counted with its file: both
  find 2342. lychee alone finds 374: 342 in `.txt` files (F18); 27 in worktrees checked
  out inside four clones, which are not of those trees ([tree](#tree-the-files)); 3
  `data:` addresses in style sheets; and the `action` of 2 forms, which is where a form is
  sent and no page. anchorite alone finds 22: the `src` of 21 `script` elements, and one
  link that starts with `/` (F18). No address of F22's later pass is among them.
- **F24. GitHub's pages follow a branch that was renamed, and its GraphQL API does not.**
  Measured on 2026-12-25 with a user's token, on 107 local clones: of 1581 distinct links
  to GitHub of the API's shapes, asked in 33 requests that cost 33 points, the API had no
  object for 9. Six of their pages answer `404`. Three answer `302`, to the same path on
  `main`: links to `blob/master/` in `containerd/containerd` and `compose-spec/compose-spec`,
  whose `master` was renamed. For such a repository `ref(qualifiedName:
  "refs/heads/master")` and `object(expression: "master:<path>")` are both `null`, with no
  error.
- **F25. On a runner, the API with the job's token and the pages agree on 1075 links of
  1076, and the one is a tag's id.** Run on 2026-12-27 in a job of anchorite's on
  `ubuntu-24.04`, granted `contents: read`
  ([the run](https://github.com/farcloser/anchorite/actions/runs/52049957561), and
  [a second](https://github.com/farcloser/anchorite/actions/runs/52051440351) with the
  same counts): the distinct links to `github.com` that `anchorite list` finds in the 96
  public repositories of our six organizations that are not archived, 1076, asked by
  `anchorite check` with the job's token, then with none.
  - With the token, 1006 were asked of the API and 70 as pages, in 18 seconds: 1063
    alive, 13 dead, none refused, none unanswered. A request of the job's for a hundred
    objects of ten repositories reported `rateLimit.cost` 1, of a `limit` of 5000.
  - With none, the 1076 pages answered in four and a half minutes, two requests at once:
    1062 alive, 14 dead, and not one `429` or `503` in 1116 replies. What F4 says of
    runners was not seen, in either run.
  - The link the two differ on is to `blob/<id>/<path>`, where the id is the one of an
    annotated tag, the object, and not of its commit: the API has the file, and the page
    is a `404`.
  - Asked from a laptop the same day, in `koalaman/shellcheck`: the id of the tag
    `v0.11.0` is a `404` under `blob/`, `tree/` and `commit/`, and cut to ten digits
    under `blob/` and `commit/`, where the id of its commit is a `200` under both. The
    tag's name is a `200` under `blob/` and `tree/`, and a `404` under `commit/`, where
    `commit/master` is a `200`; `commit/go1.22.0` in `golang/go`, a tag that is no
    object, is a `404` too. The API's `object(expression:)` is a `Commit` for the tag's
    name, and a `Tag` for its id.
- **F26. On a runner, `check` in one of our repositories takes seconds under the
  defaults, and one host has a page only for a request that accepts HTML.** Run on
  2026-12-27 in jobs of anchorite's on `ubuntu-24.04`, granted `contents: read`, one for
  each of our six organizations
  ([the run](https://github.com/farcloser/anchorite/actions/runs/52055739199), and
  [a second](https://github.com/farcloser/anchorite/actions/runs/52055758628) after what
  the first found): each of the 96 public repositories that are not archived, cloned and
  checked with the job's token, under the defaults, with its own `.lint-links.toml` and
  the exclusion of `fsf.org`.
  - The 96 trees write 3854 links in 544 files, 2917 distinct when each tree counts its
    own. In the first run 2511 are alive, 24 dead, 3 unanswered and none refused; 32 are
    excluded and 347 not asked.
  - 88 of the 96 took a second or less, 5 two or three, and limen's 9, for its 337
    distinct links. Two took a minute or more: each has links that are unanswered, asked
    again a minute later. Two of the three are to `localhost`, and the third had no reply
    within 20 seconds, twice, from a host that answered in the second run.
  - Of 2347 replies none is a `429`, a `403` or a `503`.
  - Two of the 24 dead links are alive. crates.io answers a `GET` `404` when its `Accept`
    does not name `text/html`, with none as with `*/*`, and `200` when it does (asked
    from a laptop the same day, of two crates its API has). In the second run, which
    asks as [the request](#ask-the-answer-for-a-target) now says, the two are alive, and
    no other dead link has another answer.
  - The other 22 are dead: 13 to GitHub, by the API and then by the page; 4 that answer
    `404`; 2 that redirect more than ten times; and 3 to files their tree does not have.
- **F27. goldmark v2.2.1 reads our documents as v1.8.8 did. Where the two differ, on
  documents written to tell them apart, each is GitHub's reading in some.** Run on
  2026-12-26: `anchorite list` built with each, on 107 local clones as they were checked
  out, prints the same 4444 places of 3126 links.
  - On the 970 documents of goldmark v2.2.1's tests (the 652 examples of CommonMark's
    specification, and the cases of its ten other test files), `list` prints 260 links
    with v1.8.8 and 255 of them with v2.2.1. The five are a destination with 33
    parentheses open at once; a `<` inside a destination written between angle brackets,
    in two links and in one definition; and a definition that starts in the middle of a
    line. GitHub's API (`POST /markdown`) renders none of the five as a link.
  - v2.2.1 reads as GitHub's API renders, on 2026-12-27, where v1.8.8 did not: a decimal
    reference written with a zero first, `&#065;`, which v1.8.8 read as octal; the mail
    address of `<b>www.a@b.example</b>`; no link in the lines after `<div` or `</a>`
    and a tab; no link of a definition whose destination and title are on lines of their
    own, with text after the title; the link after an HTML block of `<?` in a list item;
    and a link after a thousand `[`.
  - v1.8.8 read as GitHub's API renders, and v2.2.1 does not, in three writings:
    - `<!` and a letter in lower case starts a declaration for v2.2.1, as for CommonMark
      since 0.30, and not for GitHub: of `<!doctype html> [a](b.md)`, GitHub links
      `b.md`, and v2.2.1 reads no link before the `>`, nor on a line of a declaration
      that starts the line.
    - under a line of text, a line of a table's delimiters set in by four columns or a
      tab makes a table for v2.2.1 and not for GitHub: the links of a cell past the
      columns are not read, and a `www.` after a `|` is an address.
    - a numeric reference of seven or eight hexadecimal digits is not read, where GitHub
      reads one of up to eight digits, decimal or hexadecimal. Neither version reads a
      decimal one of eight.
  - Two more differences are read here as GitHub does, by [extract](#extract-the-links-of-a-file):
    v2.2.1's tree has a table before the heading that a line of `-` or `=` makes of the
    text above it, and with CR LF it leaves the `\r` on the line above a table, where an
    address that ends the line is then read otherwise.

## The design

### Shape

One binary, one process for one run, nothing kept between two runs. A run is six stages,
each a package under `internal/`, each handing the next a plain value:

```text
tree  ->  extract  ->  resolve  ->  ask  ->  judge  ->  report
files     links        targets      answers  outcomes
```

`anchorite list` stops after `resolve`. `cmd/anchorite` holds the flags and nothing else:
`internal/run` takes a run through its stages, and `internal/config` reads the
configuration.

### tree: the files

A tree is a set of named files and their contents. There are two kinds:

- **The checkout**: the files git tracks and the untracked ones it does not ignore
  (`git ls-files --cached --others --exclude-standard`), read from disk. A tracked file
  the disk no longer has (`git ls-files --deleted`) is not in the checkout: git lists it
  until the deletion is staged. Neither is a file a sparse checkout leaves out, which
  `git ls-files -t` marks `S`. The disk says which: a file marked `S` by hand
  (`git update-index --skip-worktree`) and still on disk is in the checkout, and so is a
  tracked file under a directory that cannot be opened, which git lists as deleted and
  which is then a file that could not be read.
- **A commit**: the files of that commit (`git ls-tree -r`), read from git
  (`git cat-file --batch`). The base is one. Nothing is checked out.

Both name a file as git does, which is what makes U5 exact (decision 9): whether a link's
target exists is asked of the tree's list of names, never of the file system. A submodule
is one name in that list, and none of its files is; so is a repository git does not track,
a worktree checked out inside the clone among them. A symbolic link is one name too, and
is not read: in a commit its content is the path it points at, and on disk it may point
out of the tree.

A directory is in a repository when it or a directory above it holds a `.git`. There, git
failing ends the run with status `2`: the directory is never walked in git's place.
Outside a repository the directory is walked as it is, hidden files included, and `-base`
is an error. A directory that holds no file is a name of the tree there, as it is none in
a repository, where git names files only. A directory under it that cannot be opened is an error too: the rest is
read, and the run ends with status `2`.

Files whose path matches an `exclude_path` pattern are not read. Of the rest, a file is
read when its name ends in `.md`, `.markdown`, `.html` or `.htm`, in any case (F11).

### extract: the links of a file

- **Markdown** is parsed whole, as CommonMark with GitHub's tables and autolinks (F8). A
  link is a link node, an image, or an autolink. An address written bare is one where
  cmark-gfm makes one, and ends where it ends it (F22, decision 19). What sits in a code
  span or a code block is not a link, and neither is a reference definition nothing
  refers to. HTML inside Markdown goes to the HTML extractor. An address is the one
  GitHub's page links to (F22): in a destination an entity is the character it names,
  read once, and a backslash before punctuation is that punctuation; between angle
  brackets an entity is read and a backslash is itself; an address written bare is taken
  as written.
- **HTML**: `href` of `a` and `area`; `href` of `link`, except one whose `rel` is
  `preconnect` or `dns-prefetch`, which names a host and no page; `src` of `img`,
  `script`, `iframe`, `source`, `audio` and `video`; every address of a `srcset`; and
  the address in a `meta http-equiv="refresh"`. A `base` element is honoured. An address
  is read as a browser reads it, by
  [the URL standard](https://url.spec.whatwg.org/#concept-basic-url-parser): without
  the spaces and control characters around it, and without a tab or a line break inside
  it. What a `noscript` holds is read: it is the page of a reader with no scripts.

Each link carries its file and line. The parsers are decision 7's.

### resolve: what a link points at

A link resolves to one of:

- **A web target**: an `http` or `https` URL, or a link that starts with `//`, which is
  read as `https`. Two are equal when they differ only by the case of the scheme and
  host, a default port, or a fragment. Equal targets are asked once.
- **A tree target**: any other link with no scheme. Its path is taken from the directory
  of the file that holds it, or from the tree's root when it starts with `/` (F15),
  without its query and fragment.
- **Not asked**: another scheme, a fragment of the same document, or a web target whose
  host is a name reserved for examples (F19, decision 18).

A link that does not parse, and a path that leaves the tree, are dead at this stage.

In an HTML file that has a `base` element, a relative link starts from the base's address
and not from the file: a base on the web makes web targets of them, and a base that is a
path names another place of the tree. The first `base` of a document is the one honoured.
HTML inside Markdown has none: GitHub renders no `base`.

`exclude` patterns are applied here, to the link as resolved, with its query and its
fragment, as lychee applies them (F18): a web target in the form that makes two of them
equal, a tree target as its path from the tree's root, and any other link as written. They
are applied to every link, one that is not asked or is dead at this stage included, and
the first pattern that matches is the one the report names. An excluded link is listed
and counted, and goes no further. A pattern that excluded nothing is named in the report
(U7) when the run read the whole tree; a run given paths did not read what the pattern
may match, and names none. It is a note and never changes the exit status: limen's
baseline patterns match nothing in most repositories.

### ask: the answer for a target

A tree target is looked up in the tree's names: alive when a file or a directory has that
name, dead otherwise. The report adds the name that differs only by case when there is
one, and the repository's name when the path runs into a submodule or into another
repository inside the tree.

A web target gets a `GET` (decision 4). The body is not read. The reply is sorted by the
first row it fits:

| What came back | Answer |
|---|---|
| A `2xx` | alive |
| A `3xx` with a `Location` that is a web target | The next request goes there: a hop. After ten hops, dead. |
| A `3xx` with a `Location` of another scheme | alive: the host sent the reader on, to a place anchorite does not ask |
| A `429`; a `403` or a `503` that carries `Retry-After` | unanswered, and a rate limit: the host is paused |
| A `401`, a `403` | refused (decision 5) |
| A `408`, a `5xx` | unanswered |
| Any other status: a `404`, a `410`, the rest of the `4xx`, a `3xx` with no `Location` | dead |
| The host's name does not exist (decision 6) | dead |
| No connection, a connection that was cut, a TLS handshake that did not complete, no reply within `timeout`, any other failure to resolve the name | unanswered |

"The host's name does not exist" is the resolver's own reply, and counts only in a run
where the resolver gave at least one name its address. In a run where it gave none, every
such name is unanswered (decision 6). A target that gets this reply before the resolver
gave any name its address waits for one, or for the first request of every other target
to be over: it is then dead, or unanswered and asked again as any unanswered target is.
The run's last word is the same rule: a name that does not exist is dead when, by the
end, the resolver gave some name its address.

A `Location` is read from the address that sent it, without its fragment. One that does
not parse, or that names no host, is no web target and no other scheme: dead.

anchorite follows redirects itself (decision 16). Each hop is a request of its own, to
the host it names, under that host's pacing; the answer is the last hop's, and a rate
limit pauses the host that sent it, whichever link led there.

Requests go through xhttp's transport, set for the public web: `http` links are asked
(`Cleartext`), with any TLS version and key exchange Go has by default (`Legacy`) and any
key the standard library verifies (`AnyKeys`) (F7, decision 17). The transport takes the
environment's proxy, as xhttp's does: what a proxy answers in a host's place is read as
the host's.

The request says who asks: `User-Agent: anchorite/<version>
(+https://github.com/farcloser/anchorite)`. And it asks for a page as a browser does:
`Accept: text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8`. A host may
answer a request that does not ask for HTML as if the page were not there (F26).

With `-offline`, every web target is skipped: it gets no request, has no answer, and is
counted as skipped.

#### Hosts and pacing

A host is a scheme, a name and a port. Every request of a run, a hop included, belongs to
one host, and each host has its own transport, with that host's `parallel` as xhttp's
limit (F7). Sixteen requests are in flight at most, across all hosts; that number is not a
setting. A request takes its host's place first. It then waits for its host: for a rate
limit to end, and for `interval` since the request before it left. It takes one of the
sixteen last, and leaves if its host still lets it; if not, it gives the place back and
waits again. `interval` is so counted between two requests as they leave, whatever each
waited for; xhttp's own spacing counts at its gate, before these waits, and is not used.
`timeout` runs from there: the wait for a place is not counted.

**A rate limit is the host's, not the link's.** When a host answers with a rate limit, no
request goes to it before the time it gave (F9), or for `again` when it gave none. The
targets of that host that were waiting keep waiting, and have not used their first
request. The request that met the limit is unanswered, and is asked again as the next
section says. Nothing sleeps while holding a place another host could use: a host that is
waiting gets no request, and the others go on (decision 3).

#### Asking again

Every unanswered target is asked a second time, once, from its first address: no sooner
than `again` after its first request, and not before the time its host gave. The wait runs
while the rest of the run goes on, so it adds time only to a run that would have ended
sooner than `again`. The second reply is the answer. A refused target gets no second request.

#### Patience

When the patience is spent, the run sends no more requests, and a request in flight is
given up: it had no reply within what was left. What has no answer by then is
unanswered, and the report says of each how far it got: `503 at 14:02:11, no second
request before the patience was spent` for a target that got one request, `no request
before the patience was spent` for one that got none, `301 at 14:02:11, no further
request before the patience was spent` for one a redirect sent on. A wait that reaches
past the patience is not made, a `Retry-After` or `again`: the target has its last word
at once, and a run with nothing else to do ends there.

An interrupt ends a run as the patience does. The report says `the run was interrupted`
where it would say that the patience was spent, and the status is `2`.

#### GitHub through its API

With a token, a link to GitHub of one of the shapes below is asked of GitHub's GraphQL
API and not of the page (U6, decision 10). The shape is exact, once the query and the
fragment are dropped: `/pull/7/files` is not `/pull/7`, and is a web target like any
other GitHub link the table does not have, an Actions run among them.

| Link, under `https://github.com/<owner>/<repo>` | Asked of the repository |
|---|---|
| nothing more | that it exists |
| `/commit/<commit>` | the commit of that id, or of the branch of that name |
| `/blob/<ref>/<path>`, `/tree/<ref>/<path>`, `/tree/<ref>` | the object at `<ref>:<path>` |
| `/issues/<n>`, `/pull/<n>` | the issue or pull request with that number |
| `/releases/tag/<tag>` | the tag, which has a page whether or not it has a release (F16) |

The segments are read as a browser reads them, `%20` as a space. A segment that is empty
is no shape, so a link that ends with a `/` is a page. `<n>` is a number from 1 that
GraphQL's `Int` holds; `<commit>` is asked as git reads it, a short id included; `<tag>` may
hold a `/`; a `blob` link has a path, and a `tree` link may have none.

A `ref` may hold a `/`, and the link does not say where it ends:
`blob/release/1.2/README.md` is `1.2/README.md` on `release`, or `README.md` on
`release/1.2`. Every split is asked in the same request, and the link is alive when one of
them is there. Each split is written whole, so a link of many segments would ask for the
square of its length: one with more than 64 splits is no shape, and is a page.

Where a commit goes, the API reads a tag as the commit it is of, and GitHub's pages do
not (F25): a commit's page is of a commit's id or of a branch's name, and no page is under
the id of a tag, which is an object of its own. So a `/commit/` link has its object when
what it names is a commit and no tag has that name. And a `<ref>` that may be an id, four
to forty hexadecimal digits, is asked by itself beside its path, and the link has no
object under it when it comes back as a tag. A link the API has this way and the pages do
not is dead by the table below, and is then asked as a page, as every link it calls dead.
When what is asked beside comes back with an error, the API has not said which it is: the
link has no object there either, and the error is the link's.

One request carries up to a hundred links, of any number of repositories, and a request
of that size cost one point of the token's allowance (F16): limen's 200 such links are two
requests a run, where one request for each link is the job's whole hourly allowance in
five runs (F10, F17).

A reply that is a `200` and has a `data` that is not `null` answers each of its links,
by the first row the link fits. An error is a link's when its `path` leads to what was
asked for that link, or to the link's repository. A link asked as several splits has the
object when one of them has it. An error whose `path` leads to nothing that was asked, or
that has none, is every link's that the reply has no object for, after the link's own: the
reply is not whole, and a `null` in it is not GitHub saying that the thing is not there.

| What came back, for one link | Answer |
|---|---|
| The object | alive |
| An error of type `NOT_FOUND` | dead |
| An error of type `FORBIDDEN` | refused |
| Any other error | unanswered |
| `null`, and no error | dead |

GitHub sends a `null` with an error as it sends one without (F16), so the error is read
before the `null`. A link that is dead by this table is then asked as a page, and the
page's answer is the link's: GitHub has pages of its own with the shape of a repository's
address (F16), and its pages follow a branch that was renamed, of which the API knows
nothing (F24). The page is what a reader gets, and the API stands in for it only where it
says that the thing is there, or that it cannot say. Dead links are few, so the pages
asked are few.

The detail of a link the API answered for starts with `GitHub's API:`, followed by the
error's message, or by what the repository has none of: `no such commit`, `no such file
or directory`, `no such issue or pull request`, `no such tag`. A link that both call dead
has the page's detail, then the API's in brackets: `404 Not Found (GitHub's API: no such
tag)`. The link's `asked` has the request to the API, with the API's address, and after it
the requests for the page when there were some.

Any other reply answers for none of its links: they are all unanswered, with the status
and the API's message as the detail when it sent one (`502 from GitHub's API: Bad
Gateway`), and asked again as any unanswered target is ([Asking again](#asking-again)),
except after a `401`. A redirect is such a reply: the API is not followed elsewhere, and
neither is the token. What else follows is the first row the reply fits:

| What came back, for the request | What follows |
|---|---|
| A `401` | The detail is `GitHub rejected the token`, and nothing is asked again. No other request goes to the API: a link it was not asked about yet has the same detail. The run asks every link that is not the API's, reports, and ends with status `2`. |
| `x-ratelimit-remaining: 0` | The allowance is spent (F10): the API is paused, as any host is, until `x-ratelimit-reset`, or for `again` when that is no time. |
| `retry-after` | The API is paused for that long. |
| A `200` with no such `data`, a `403` or a `429`, with neither header | The API is paused for `again`. GitHub's second limit is a `200` or a `403`, and GitHub asks for a minute at least when it names no wait (F10); a `429` is a rate limit from any server (F9). |
| Anything else: a `5xx`, another `4xx`, a body that is not the API's, no reply | Nothing more. |

A query anchorite built wrong is a `200` with no such `data` too: every GitHub link is
then unanswered, with GitHub's message, and held on the default branch.

The API's address and the address of GitHub's pages are read from the variables GitHub
Actions gives a job ([Environment](#environment); [default environment
variables](https://docs.github.com/en/actions/reference/workflows-and-actions/variables)).
The token is read from the environment, sent to the API's address and to nothing else, and
never printed. It is sent over `https` only, or to a loopback address, which no network
carries: an API address that is neither is an error, and so is a variable that holds no
`http` or `https` address. So is a token that holds a space or a control character, a line
feed at its end among them: it is no token, and it is not sent. A request carries some
such tokens whole, some without the spaces at their ends, and some not at all: what the
environment holds is what is sent, or nothing is. anchorite says so on standard error,
asks GitHub's links as pages, and ends with status `2`. Without a token, every GitHub link
is a web target, and anchorite says so once, on standard error, in a run that has a link
the API would have answered for.

The API is a host like any other to the pacing: a pause of the API's is a pause of that
host, set before another request can go to it, and a request to it takes one of the run's
places and has `timeout` for its reply, body included.

### judge: what is held

- A dead link is held, whatever the base.
- A refused or an unanswered link is held, unless the run has a base and the base has
  the link.

Whether the base has a link is decided by reading the base commit with the same `tree`,
`extract` and `resolve` stages, under the run's own configuration, with nothing asked. A
link the base has and the change writes a second time is not an addition: two links are
the same when they resolve to the same target, so one written to another part of the
page, or in another file, is the base's. A link of the base that an exclusion takes is
none of its links: it goes no further there either.

The base is a commit the repository holds, by any name git resolves to one: a short id is
a commit's where no other commit and no tag has it, whatever file or tree shares it. A
name that resolves to no commit, a commit a shallow clone does not hold among them, is an
error, and so is `-base` outside a repository: anchorite says so on standard error, checks
the tree with no base, so that every refused and every unanswered link is held, and ends
with status `2`. So it does when git fails on the name, or is stopped there, and the error
is then git's: only git saying that the name is none makes it no commit.

A base is as large as the tree, and a run does not hold it whole: its files are read one
at a time, and of what they write only the targets are kept. A file of
the base that git cannot give is an error too: the base ends there, a link that only a
later file of it writes is held, and the run ends with status `2`.

### report: what is printed

The report is built from the judged links in one pass, sorted by file and line, in the
format asked for. The JSON report has a `schema` number, raised when a field changes
meaning or goes.

### Dependencies

| Dependency | For |
|---|---|
| `go.farcloser.world/xhttp` | The transport, the limits, `Retry-After` (F7) |
| `go.farcloser.world/toml` | The configuration |
| `github.com/yuin/goldmark/v2` | Markdown (decision 7) |
| `golang.org/x/net/html` | HTML (decision 7) |
| `git`, the program | The tree (decision 8) |

No git library, no GitHub client library, no command-line framework.

### Testing

Tests are black-box, as
[the book's testing chapter](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/book/testing.md)
asks: the built binary, run as a child process.

- **Trees** are made in a temporary directory with `git init`, with a base commit where
  the case needs one.
- **Hosts** are local servers on `127.0.0.1`, one port each. A host is a scheme, a name
  and a port, so each server is its own host to the pacing, and a redirect from one to
  another crosses hosts, with nothing in the code for the tests' sake.
- **`https`** hosts have a certificate the test makes, named to the child in
  `SSL_CERT_FILE` (F21). Such a server is set to TLS 1.2 or given an RSA key where a case
  is about the transport's settings (decision 17).
- **GitHub** is two local servers: the test gives the child `GITHUB_GRAPHQL_URL` and
  `GITHUB_SERVER_URL`, as a job on a GitHub Enterprise server has them. The one behind
  the first reads the documents anchorite writes, and refuses one it cannot read whole,
  so a document that is not what the tests expect fails them.
- **Time**: `again`, `timeout`, the intervals and `-patience` are settings, and the tests
  set them in milliseconds. `Retry-After` counts whole seconds, so those cases wait one.
  A report gives the time of a request to the second, and it is all that says when a
  request left: the cases that hold a second request to `again` after the first wait two.
- **Extraction** has a corpus: documents with the links expected of each, the traps of F8
  among them, and the bare addresses of F22 as GitHub's API renders them.
- **Each row of the answers tables and each use case has a case named after it.** The row
  of open point 4 has one that a machine with no resolver skips.

Before limen's lane moves to anchorite, two comparisons are run on every one of our
repositories, and every difference is explained in this document:

- `anchorite list` against `lychee --dump`: the links found (F23 is that comparison on
  2026-12-25);
- on an Actions runner, with the job's token, the API's answer for each GitHub link
  against its page's: the table of shapes holds only as far as the two agree (F25 is that
  comparison on 2026-12-27, on our public repositories).

### Distribution

Releases come from limen's release lane for Go programs: binaries for darwin/arm64,
linux/amd64, linux/arm64, windows/amd64 and windows/arm64, with checksums and signed
provenance. limen's baseline pins anchorite, and
[hermetic](https://github.com/forkcloser/hermetic), our tool installer, installs it with
its authenticity verified, which lychee's releases do not allow (F6).

### When limen's lane moves

#### What leaves limen

When the lane moves to anchorite, its recipe (F1) is one call to `anchorite check`. It
keeps what is the lane's to know: the configuration files it passes, the pull request's
base, and the token, which on a laptop it reads from `gh`. The rest goes:

| Today, in limen | With anchorite |
|---|---|
| `jq` sorts lychee's JSON report into the host's answer and no answer. | The four answers are the report's, and the exit status says whether a link is held (decision 1). |
| The recipe sleeps a minute, writes the unanswered links to a document and runs lychee on it. | [Asking again](#asking-again). |
| The recipe unpacks the base with `git archive`, lists its links with another lychee run and compares the two lists. | `-base`: anchorite reads the base's files from git ([tree](#tree-the-files)). |
| The recipe lists commit pages with a lychee run of their own and asks each of the API through `gh`, up to three times. | [GitHub through its API](#github-through-its-api). |
| The baseline excludes GitHub's `blob/` and `tree/` pages, so no one checks them. | They are asked of the API. |
| The baseline sets lychee's retries (`max_retries`, `retry_wait_time`). | [Hosts and pacing](#hosts-and-pacing). |
| The pin opts out of authenticity, and Windows on arm64 has no lychee. | [Distribution](#distribution). |

The recipe's 526 lines of tests (F1) go with it: the policy they test is tested here
([Testing](#testing)).

The baseline's exclusion of `fsf.org` stays. By the baseline's own comment its server
offers one key exchange, DHE, and Go's TLS does not do DHE either.

#### What a repository sees change

The day its lane moves:

- **File and directory links to GitHub are checked.** Nobody checks them today. Of our
  805, 714 name a branch (F20): a file renamed on that branch is then a dead link, held
  on every pull request of every repository that links it, until the link is fixed.
- **A `401` or a `403` is refused, not dead.** Today it fails every pull request; here it
  fails the one that adds the link, and the default branch's runs. The book's policy
  (F1) changes with the lane.
- **A link to a host whose name does not exist is dead** (decision 6). Today the lane
  reads a failure that has no status as no answer
  ([security.just](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/.limen/just/security.just#L140-L142)),
  and no answer passes a pull request whose base has the link. Whether lychee gives such
  a name no status was not tried.
- **A link that starts with `/` is checked.** lychee lists none (F18).
- **URLs in `.txt` files are not checked** (F11, F18).
- **A base that is no commit ends the run with status `2`.** Today every link is then
  held, and the run goes on.
- **In a private repository, a GitHub link of no shape in the table is dead.** Its page
  answers a runner `404`, where lychee's token passes it today (F3, open point 2).
- **With no token, GitHub links are asked as pages,** and the run says so. Today the
  lane fails when the tree has a commit link. A runner is turned away from those pages
  (F4), so there they are unanswered.

Unchanged: neither lychee nor anchorite asks a link to a name reserved for examples
(F18, F19), nor the `href` of a `preconnect` or `dns-prefetch` link.

### What is expected to be added

- **Fragments inside the tree**: `guide.md#install` checked against the headings of
  `guide.md`, by GitHub's rule for heading identifiers.
- **Annotations**: a third format that GitHub Actions shows on the pull request's lines.
- **A root for an HTML site**: what a link that starts with `/` means in a tree that is
  published under a path.

## Decisions

Dated 2026-12-24 unless one gives its own date. Each says what was decided, what was
rejected, and why.

1. **Four answers, and no list of accepted statuses.** Rejected: two answers and a list of
   statuses to count as alive, which is lychee's model. A status on such a list is
   accepted from every host and for good, so it hides the day the page really goes; and
   an unanswered link has no place in two answers (see [Why](#why)). The fourth answer is
   decision 5's.
2. **The policy is the tool's, not the lane's.** What is held, what is asked again and
   what a change adds are anchorite's, under its tests. Rejected: a checker with a recipe
   around it, as today (F1): the policy is then shell that parses another program's
   report.
3. **Retries belong to the run, not to the request.** anchorite uses xhttp's transport,
   limits and `Retry-After` reader, and schedules the second request itself. Rejected:
   xhttp's `retry` transport, which waits inside the request as lychee does; that wait
   holds a place, and is paid once for each link of a host that limits its rate (F5).
4. **`GET`, never `HEAD`.** `GET` is what a reader's browser sends. Rejected: `HEAD` first.
   A server that routes only `GET` answers a `HEAD` with an error of its own, and a `HEAD`
   followed by a `GET` is two requests to a host that counts them.
5. **A `401` and a `403` are refused, an answer of its own.** Like a `429`, they are
   about who asks, never about the page: a login, or a host that turns robots away.
   Rejected: dead, which is today's lane. A page that starts turning robots away would then
   fail every pull request of every repository that links it, for a change none of them
   made. Rejected too: unanswered, which would ask again a host that has just said no.
   The link is still held where it is added and on the default branch, and an exclusion
   records one that cannot be checked from here (U7).
6. **A host name that does not exist is dead; every other failure to reach a host is
   unanswered.** A domain that is gone is the commonest way a link dies, and the name
   system says so in a reply of its own. Rejected: every failure to resolve as unanswered.
   A link to a domain that is gone would then pass every pull request whose base has it,
   and be held only on the default branch. A run where the resolver gave no name its
   address is set apart because the machine then has no network, and may hear "no such
   name" for every name (open point 3).
7. **Markdown by goldmark, HTML by `golang.org/x/net/html`.** Rejected: a Markdown parser
   of our own, which is CommonMark's whole specification to implement and keep (F8).
   goldmark has no dependency (F14), and both parsers sit behind `extract`, where either
   can be replaced.
8. **git is run as a program.** Rejected: a git library. The two commands that list a
   tree, and the one that reads a commit's files, are all anchorite needs of git, and git
   is on every machine that has a repository to check.
9. **A link into the tree is checked against git's names.** Rejected: asking the file
   system, which answers yes on a Mac to a name GitHub does not serve (F13, U5), and
   cannot be asked about a commit that is not checked out. A link into a submodule is
   dead by the same rule: the tree has no file there.
10. **GitHub links are asked of the GraphQL API, by exact shape, and the token goes
    nowhere else.** Rejected: the page, which a runner is turned away from (F4). Rejected:
    the REST API, where each link is a request: limen's links alone would spend the job's
    hourly allowance in five runs, and a busy hour has more (F10, F17). One GraphQL
    request answers for a hundred links at the cost of one (F16). Rejected: a shape read
    as a prefix, which would ask the API about a page it does not describe. Rejected: a
    second variable for the token, `GITHUB_TOKEN`, which `gh` reads after `GH_TOKEN`:
    Actions sets neither, and one name is one place to look.
11. **The configuration is TOML, and a `.lint-links.toml` of today is valid as it is.**
    Rejected: a format of our own choosing with a migration: twelve repositories have the
    file, and their two keys and every pattern in them need no change (F12).
12. **No cache between runs.** Rejected: remembering an answer for a day, as lychee can. A
    remembered answer is what lets a dead link pass, and CI starts from nothing anyway.
13. **No Go API.** Rejected: exported packages from the start. Nothing but the command
    needs them, and an exported package is a contract to keep. The module's root package
    goes when `cmd/anchorite` arrives.
14. **Exit statuses `0`, `1` and `2`,** as `diff` and `grep` use them: `1` is the answer,
    `2` is trouble. Rejected: numbers of our own, which every caller would have to learn.
15. **The name.** A link in HTML is an anchor.
16. **anchorite follows redirects itself, one request for each hop.** Rejected: the
    client's own following (F7), which sends every hop through the first host's
    transport: the host the redirect names is then asked outside its pace, and while it
    is paused.
17. **The transport is set for the public web: `Cleartext`, `Legacy`, `AnyKeys`.** The
    measure is decision 4's, a reader's browser: a page a browser opens is alive.
    Rejected: xhttp's default, under which no public host answers (F7), and any level
    between, which would call unanswered a page that every reader sees.
18. **A name reserved for examples is not asked** (F19). A link to `example.com` is
    written to be read, not followed, and lychee leaves it out too (F18). Rejected:
    asking it, which makes a dead link of every example under `.test` or `.invalid`.
19. **A bare address is read by cmark-gfm's rules, written in anchorite** (2026-12-25,
    F22). An address read with the `;` after it is asked with it, and found dead. Rejected:
    goldmark's Linkify, which stays for mail addresses alone, since those are not asked;
    Linkify with other expressions, which moves where an address starts and not where it
    ends; and github.com's later pass, whose rules are not published. An address that
    pass alone links is not listed, and our repositories have none (F23). `ftp://` is not
    read bare, as on github.com.

## Open points

1. **The defaults**: two requests at once for a host, sixteen in all, a hundred links in
   a request to GitHub, a patience of five minutes; `again` at a minute is today's lane.
   On a runner, in our public repositories, no host turned a request away under them and
   no run came near the patience (F25, F26). Those runs had the job's token and three
   links unanswered at most: what the defaults do in a run that many hosts turn away is
   not measured.
2. **The job's token in a private repository.** F25 is of public repositories. The
   lane's job is granted `contents: read` alone
   ([limen-security.yaml](https://github.com/farcloser/limen/blob/0f689ccca5db49c581621e2592f7216280660751/.github/workflows/limen-security.yaml#L28-L29));
   whether a private repository's own issues and pull requests then answer `FORBIDDEN`,
   and are held as refused, is not known: it takes a run in a private repository, and
   none was made. And a private repository's links of no shape in the table are pages,
   which answer a runner `404`: dead, where lychee's token passes them today (F3).
   Counted on 2026-12-27 with `anchorite list`, in the two private repositories that are
   on limen, as they were checked out: no link of theirs to a private repository is of
   no shape, and one of the two links four of its own issues.
3. **A machine with no network.** Whether macOS's resolver, which Go asks there, says
   "no such name" when there is no network is not established; the rule under
   the answers table is there for it, and is to be tried on a laptop with its network off.
4. **One row no local server reaches.** "The host's name does not exist" needs a
   resolver that says so. Its test asks the machine's resolver for a name under
   `.invalid` first, and is skipped where the reply is anything else: it runs on a
   machine with a network, and proves nothing on one without.
