# HTML in Markdown

Inline: <a href="inline.html">text</a> and <img src="inline.png"
alt="over two lines"> and <a
href="second-line.html">text</a>.

<div align="center">
  <a href="block.html"><img src="block.png" srcset="small.png 1x, large.png 2x"></a>
</div>

<base href="https://base.farcloser.world/">

A [link after a base](after-base.md) starts from the file all the same.

<details>
<summary>More</summary>

A [link between two blocks](between.md).

</details>

<script>
var text = '<a href="in-script.html">';
</script>

<script>
// What follows the end of a block on its line is still the block's.
</script> <a href="after-script.html">text</a>

<!-- a comment that ends
on another line --> <img src="after-comment.png">
