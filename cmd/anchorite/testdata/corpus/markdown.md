# A [heading link](heading.md)

An [inline link](https://inline.farcloser.world/a "with a title"), an
![image](images/one.png), an autolink <https://angle.farcloser.world/b>,
a bare https://bare.farcloser.world/c, a bare www.farcloser.world/d,
and an address someone@farcloser.world.

A [full reference][full], a [collapsed reference][], a [shortcut reference],
and a [label nothing defines][undefined].

[full]: reference/full.md
[collapsed reference]: reference/collapsed.md "titled"
[shortcut reference]: <reference/with space.md>
[unused]: reference/unused.md

- a [link in a list](list.md)
  - a [link in a nested list](nested.md)

> a [link in a quote](quote.md)

| a [link in a row](row.md) | b |
|---|---|

A [link whose text
runs over two lines](two-lines.md), a link around an image
[![badge](badge.svg)](badge-target.md), an [empty one](), and
a [destination in angle brackets](<angle brackets.md>).

Trailing punctuation stays out of a bare one: https://bare.farcloser.world/e.
Brackets that balance stay in: https://bare.farcloser.world/f_(g).

A backslash before punctuation is not part of a destination, and an entity is
the character it names: [escaped](a\_b.md), [entity](q.html?a=1&amp;b=2),
[brackets](https://wiki.farcloser.world/Foo_\(bar\)), ![image](one\_two.png),
an [escaped entity](x\&amp;y.md), a [name with no semicolon](r.md?a=1&copy=2)
and a [reference][escaped].

[escaped]: r\_s.md?a&amp;b

Between angle brackets an entity is read and a backslash is itself:
<https://angle.farcloser.world/?a=1&amp;b=2>, <https://angle.farcloser.world/a\_b>.
Bare, both are as written: https://bare.farcloser.world/?a=1&amp;b=2 and
https://bare.farcloser.world/a\_b there.

An entity is read before a backslash: [first](b&#92;_c.md), [then](e\&#95;f.md).

An entity is read once: [twice](a&#38;amp;b.md), ![twice](i&#x26;lt;j.png),
<https://angle.farcloser.world/?a&#38;amp;b>, [named](d&amp;#38;e.md) and a [reference][twice].

[twice]: r&#38;quot;s.md

A backslash before what is no punctuation is itself: [kept](g\h.md).
