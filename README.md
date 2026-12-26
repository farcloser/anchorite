# anchorite

A link checker for a repository's Markdown and HTML: a dead link fails, and a
host that did not answer is asked again, then named.

It is written to replace lychee in
[limen](https://github.com/farcloser/limen)'s links lane, where the difference
between "the page is gone" and "the host did not answer" decides whether a
pull request fails.

## Use

```text
anchorite check [-config file]... [-base commit] [-offline] [-patience duration]
                [-format text|json] [path]...
anchorite list  [-config file]... [-format text|json] [path]...
anchorite version
```

`anchorite check` reads the Markdown and HTML files of the repository it is run in, asks
every link they write, and reports the ones that are not alive. A link gets one of four
answers:

| Answer | What was learnt | The run |
|---|---|---|
| alive | The tree has the file, or the host gave the page. | passes |
| dead | The tree has no such file, or the host says the page is not there. | fails |
| refused | The host would not show the page to who asked: a `401`, a `403`. | fails |
| unanswered | Nothing was learnt: no reply, a server error, a rate limit. The link was asked a second time first. | fails |

Its exit status is `0` when no link is held, `1` when one is, and `2` when the run could
not be completed: a wrong flag, a configuration that does not parse, a token GitHub
rejected.

- `anchorite list` reports what `check` would ask, and asks nothing.
- `-offline` asks no host: only the links into the tree are checked, by git's names, so a
  link in the wrong case is found on a Mac as GitHub will see it.
- `-base <commit>` is for a pull request, which answers for the links it adds: a refused
  or an unanswered link that commit already has is reported and does not fail the run. A
  dead link fails it either way.
- With a token in `GH_TOKEN`, a link to a repository on GitHub, or to a commit, a file, a
  directory, an issue, a pull request or a tag of one, is asked of GitHub's GraphQL API, a
  hundred links in a request, in place of the page, which turns a CI runner away. A link
  the API calls dead is then asked as a page, which has the last word. The token goes to
  the API and nowhere else.
- `-config <file>` names a TOML file: the links never asked (`exclude`), the files never
  read (`exclude_path`), and the pace of a host that asks for a slower one.
- `-format json` is the report for a program: every link, each request made for it, and
  whether it holds the run.

[The design](./docs/design.md) has the whole of it: every flag, the configuration, the
reports, how each host is paced, and the reasons.

## Install

A [release](https://github.com/farcloser/anchorite/releases) carries the command for
macOS, Linux and Windows, with an SBOM for each archive and a signed `checksums.txt`. From
a clone, `just do build go release` builds the command into `.build/`.
