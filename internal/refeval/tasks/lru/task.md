# A least-recently-used cache

Write one file, `lru.dx`, a package with a cache of string keys and
int values that holds at most `capacity` entries:

```
pub fn Cache.new(capacity: size) -> Cache
pub fn (c: mut Cache) get(key: string) -> Option[int]   // a hit makes the key the most recently used
pub fn (c: mut Cache) put(key: string, value: int)      // sets or replaces; the key becomes the most recently used
pub fn (c: Cache) len() -> size
pub fn (c: Cache) keys() -> List[string]                // most recently used first
```

When `put` adds a key to a full cache, the least recently used entry
is dropped first. A cache of capacity 0 holds nothing.
