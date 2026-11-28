# An HTTP handler

Write one file, `handler.dx`, a package with a handler for the
package `net/http`:

```
pub fn handle(r: http.Request) -> http.Response
```

- `GET /hello` answers 200 with the body `hello, NAME`, NAME the query
  parameter `name`, or `world` without one.
- `POST /echo` answers 200 with the request's body, and the header
  `Content-Type: text/plain`.
- Any other method on those two paths answers 405, with the body
  `method not allowed`.
- Any other path answers 404, with the body `not found`.
