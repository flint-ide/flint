# Agent report: fix flaky login test

Some **bold**, *italic*, ~~struck~~ and `inline code` text, plus a [link to the PR](https://github.com/example/flint/pull/42) and an autolink <https://example.org>.

## Heading 2
### Heading 3
#### Heading 4

> A blockquote from the review.
>
> > Nested quote with `code`.

- first item
- second item
  - nested item A
  - nested item B
    - third level
- third item

1. step one
2. step two
   1. sub-step
3. step three

- [x] done task
- [ ] open task

| Package | Status | Time |
|:--|:-:|--:|
| `internal/auth` | **pass** | 1.2s |
| `internal/agent` | fail | 14.8s |
| [docs](https://example.org) | skip | - |

```go
package main

import "fmt"

// main prints a greeting and a very long line that should scroll horizontally rather than wrap in the code block.
func main() {
	fmt.Println("hello, world", 42, true, nil, []string{"a", "b", "c"}, map[string]int{"x": 1})
}
```

```diff
- old line
+ new line
```

![sample]({{img}})

---

Final paragraph with a hard  
line break, an emoji 🚀, CJK 日本語のテキスト and <b>raw html</b> that Fyne will drop.
