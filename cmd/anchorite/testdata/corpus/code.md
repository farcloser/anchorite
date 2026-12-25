# What is code is no link

A span: `[span](span.md)` and `https://span.farcloser.world/`.

```
[fenced](fenced.md) https://fenced.farcloser.world/
```

~~~markdown
[tilde](tilde.md)
~~~

    [indented](indented.md) is code after a blank line

A paragraph is not interrupted by an indent:
    [continued](continued.md) is still the paragraph.

- an item

  [in the item](in-item.md), indented two

      [code in the item](code-in-item.md), indented six

    [four under an item](four.md) is the item's paragraph

1. an ordered item

   ```
   [fenced in an item](fenced-in-item.md)
   ```

   [after the fence](after-fence.md)

An escaped \[bracket](escaped.md) is text, and so is a
<!-- comment with a [link](commented.md) and https://commented.farcloser.world/ -->
comment.

A fence that never closes runs to the end:

```
[unclosed](unclosed.md)
