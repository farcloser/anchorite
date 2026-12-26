# anchorite

A link checker for a repository's Markdown and HTML: a dead link fails, and a
host that did not answer is asked again, then named.

It is written to replace lychee in
[limen](https://github.com/farcloser/limen)'s links lane, where the difference
between "the page is gone" and "the host did not answer" decides whether a
pull request fails.

[The design](./docs/design.md) says what it is for and how it is built. `anchorite list` reports every link the tree's files write, with what each resolves to
and whether it would be asked, and asks nothing. `anchorite check` asks them: a link into
the tree of the tree, and a link to the web of its host, each host in its pace. It fails
on a link that is dead, refused or unanswered. With `-base <commit>` a pull request
answers only for the links it adds: a refused or an unanswered link that commit has
already is let through. With a token in `GH_TOKEN`, a link to a repository on GitHub, or
to a commit, a file, a directory, an issue, a pull request or a tag of one, is asked of
GitHub's GraphQL API, a hundred links in a request, in place of the page; a link the API
calls dead is then asked as a page, which has the last word. There is no
release yet.
