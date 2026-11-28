# A record in JSON

Write one file, `user.dx`, a package with:

```
pub struct User {
    pub name: string
    pub age: int
    pub email: Option[string]  // absent or null in the JSON when None
    pub tags: List[string]
}

pub fn to_json(u: User) -> string
pub fn from_json(text: string) -> Result[User, Error]
```

`to_json` writes a compact JSON object with the members `name`,
`age`, `email` and `tags`, in that order; `email` is `null` when it is
`None`. `from_json` reads one back. It fails on text that is not such
an object, and on an `age` below zero, with the message
`age must not be negative`.
