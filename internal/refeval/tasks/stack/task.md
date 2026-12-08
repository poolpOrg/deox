# A generic stack

Write one file, `stack.dx`, a package with a generic type `Stack[T]`
that works for any element type, including one that cannot be copied:

```
pub fn Stack[T].new() -> Stack[T]          // an empty stack
pub fn (s: mut Stack[T]) push(x: T)        // x on top, kept
pub fn (s: mut Stack[T]) pop() -> Option[T] // the top, removed; None when empty
pub fn (s: Stack[T]) peek() -> borrow Option[T] // the top, left in place
pub fn (s: Stack[T]) len() -> int
pub fn (s: Stack[T]) is_empty() -> bool
```
