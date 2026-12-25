# anchorite

A link checker for a repository's Markdown and HTML: a dead link fails, and a
host that did not answer is asked again, then named.

It is written to replace lychee in
[limen](https://github.com/farcloser/limen)'s links lane, where the difference
between "the page is gone" and "the host did not answer" decides whether a
pull request fails.

[The design](./docs/design.md) says what it is for and how it is built. Of its commands,
two are there. `anchorite list` reports every link the tree's files write, with what each
resolves to and whether it would be asked, and asks nothing. `anchorite check -offline`
asks the links into the tree, and fails when the tree has no file for one. `anchorite
check` without `-offline`, which asks the web, is not written yet, and there is no
release.
