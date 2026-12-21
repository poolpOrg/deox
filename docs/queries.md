# Database access past rows: a design sketch

Status: built. Every step of "How it would be built" is done, and
its *Done* paragraph says what was built and how it is tested; the
PostgreSQL halves of steps 2 to 4 are deox-postgres's pull requests
1 to 3. The sketch was
written to answer the backend persona's "not yet a fit if you want an
ORM" (htdocs/personas.html): what deox offers past the typed rows
of docs/reflection.md step 7, and what it leaves out on purpose.

Issue: [#70](https://github.com/poolpOrg/deox/issues/70).

## Why

`std/database/sql` is Go's `database/sql` without a pool: a `Conn`
with `exec`, `query`, `query_row` and `prepare`, rows read one at a
time, transactions that cannot be left open, and a value that never
becomes part of a query's text (SPEC §5, `sql`). Since reflection's
step 7 a row comes back as a struct:

```
struct User {
    @tag("sql", "user_id")
    pub id: int
    pub name: string
    pub email: Option[string]
}

let all = db.query("select user_id, name, email from users", &[])?.scan_all[User]()?
```

Three things are still written by hand in every backend, and are what
people mean when they ask for an ORM:

- **Going in.** A struct is taken apart field by field into
  `[sql.text(u.name), sql.opt_text(u.email), ...]`, in the order of
  the `?` in the text. Insert a column in the middle and every call
  is wrong, silently when two neighbours have the same type.
- **The schema.** There is no way to bring a database from one version
  of its tables to the next. Every program writes its own `create
  table if not exists` and its own table of versions, or does not.
- **Knowing a query fits.** A query is a string. That it names columns
  that exist, that its row fits the struct it is scanned into and that
  its parameters are the ones given is found out when it runs, by the
  user who runs it.

The PostgreSQL driver, the module `github.com/poolpOrg/deox-postgres`,
adds a fourth: its parameters are `$1`, `$2`, so `exec_named` and
anything built on names do not work there, while SQLite takes `:name`.

## How others do it

- **GORM (Go), ActiveRecord, Django, Hibernate: a full ORM.** A struct
  is a table. Queries are built by methods, `db.Where("age > ?",
  18).Find(&users)`, relations are loaded behind the program's back
  (lazily or by `Preload`), and the library keeps what it has loaded.
  It is the fastest start and the most common complaint: N+1 queries
  that nothing in the code shows, SQL that is not what was meant, and
  a second query language to learn on top of SQL. GORM does it with
  reflection at run time and strings for conditions, so it checks less
  than it seems to.
- **Ecto (Elixir).** A schema declared in code, changesets for what
  may change and how it is validated, and a query macro, `from u in
  User, where: u.age > 18`, checked at compile time against the
  schema. No lazy loading: `preload` is explicit. Migrations are
  modules of their own, run in order and recorded in a table.
- **Diesel (Rust): a typed query builder.** `diesel print-schema` turns
  the database into a Rust module of tables and columns as types, and
  `users.filter(age.gt(18)).load::<User>(conn)` is checked by the type
  system: a column of another table, a comparison of a text with an
  integer, a result that does not fit `User`, are compile errors. The
  cost is the type machinery: each query is a deep generic type, error
  messages are long, and large schemas compile slowly. `diesel
  migration` runs SQL files in order.
- **sqlc (Go, and Kotlin, Python): SQL first, checked, generated.**
  Queries are written in SQL files, each named, `-- name: UserByEmail
  :one`. sqlc parses them with the database's own grammar against the
  schema, which it reads from the migration files, and generates a
  function per query with a struct for its parameters and one for its
  row. Nothing runs at build time but the generator; the query is the
  SQL the database runs. It needs a parser per dialect (PostgreSQL's
  own, a MySQL one, SQLite's), and what it cannot parse it cannot
  check.
- **sqlx (Go) and SQLx (Rust).** Go's sqlx binds a struct to `:name`
  parameters and scans rows into structs, rewriting `:name` into the
  driver's placeholders itself; nothing is checked before run time.
  Rust's SQLx `query!` macro sends each query to a live database at
  compile time, which describes its parameters and columns, and checks
  them; offline builds use a file of descriptions saved beforehand.

What the persona wants from these is the second half of each: the
struct going in as easily as it comes out, migrations, and a query
known to fit before production finds out. Few of them want the first
half, a query language that is not SQL.

## The decision

**No ORM and no query builder, in std or proposed as a module.**
deox gets the sqlc shape without sqlc's parser: SQL written by
hand, a struct for what goes in and one for what comes out, bound to
the query once, and checked against the real database by a test. The
pieces, each small:

1. a struct binds a query's named parameters, as a row fills a
   struct;
2. `:name` works over every driver;
3. migrations, applied in order and recorded;
4. a query bound to its two types, `sql.Query[P, R]`, which a test
   checks against a database the migrations built.

Why not the others:

- **A full ORM** is hidden work, which SPEC §1 rules out in its
  second goal: a lazy relation is a query and an allocation where the
  code shows a field read. Its cache of loaded objects is shared
  mutable state, which ownership makes a `shared` handle per row and a
  question at every borrow. And an agent writes SQL well, from the
  corpus every model has, and a library's query methods badly, from
  none (goal 5).
- **A query builder checked at compile time** needs the schema in the
  compiler, as Diesel's generated module or Ecto's schemas, and types
  computed from types to say what `users.filter(age.gt(18))` returns.
  deox checks a generic declaration once where it is written
  (SPEC §3.1) and has no type-level functions to compute a result
  type from a column list. It could generate a module per schema as
  Diesel does, but each query would still be a second language over
  SQL, and the compile time step 7 measured for json grows with every
  field the builder unrolls.
- **sqlc's own check, at compile time,** needs a SQL grammar per
  dialect in the compiler, kept in step with PostgreSQL's and
  SQLite's. Asking the database itself is exact for every dialect and
  costs nothing to keep. SQLx asks it at compile time, which puts a
  database, or a saved file of descriptions, in every build. Here the
  question is asked by a test, which `deox test` already runs, against
  an in-memory SQLite or a test server, built by the same migrations
  production runs.

The check is weaker than sqlc's in one way: it is in a test, so a
query that no test checks is not checked. `sql.Query` makes the check
one line per query, and step 4 gives the package a function that
checks a list of them, so that one test holds them all.

## Structs going in

The same rule as `scan`, the other way. A field gives the parameter
its `sql` tag or its own name names:

```
struct NewUser {
    pub name: string
    pub email: Option[string]
}

let r = db.exec_struct("insert into users (name, email) values (:name, :email)", NewUser{ name: "ada", email: None })?
```

- Every parameter of the statement must be given by a field: one that
  is not is an error of kind `Arguments`, `parameter 2 of the
  statement is given by no field: write it as :field, naming a field,
  or tag the field with @tag("sql", ...)`.
- A field the statement does not name is not bound, as a column the
  struct does not have is not read. The same struct serves the insert,
  which leaves out `id`, and the update, which names it.
- A field is of the types `scan` reads: `int`, `i64`, `float`, `f64`, `bool`,
  `string`, `Decimal`, `Date`, or an `Option` of the first five, `None`
  for NULL. Another is refused where the call is written, by the
  bound, as `scan` is.
- The forms are `exec_struct` and `query_struct`, on `Conn`, `Tx` and
  `Stmt`, beside `exec_named` and `query_named`. There is no
  positional form: the order of fields would become the order of `?`,
  and the point is that moving a field changes nothing.

## Named parameters over every driver

SQLite understands `:name`, `@name` and `$name` and says where each
is (`sqlite3_bind_parameter_index`). PostgreSQL understands only
`$1`. The PostgreSQL driver rewrites the text it is given before it
sends `Parse`: each `:name` outside a string, a quoted identifier, a
dollar-quoted body and a comment, and not the second colon of a `::`
cast, becomes `$n`, the same name the same `n`; it keeps the names for
`param_index`. A text that mixes `:name` and `$1` is refused. The
dialect's rules are the driver's, so `sql` stays free of any SQL
grammar and no interface changes.

## Migrations

```
@embed("schema/001_users.sql") let m001: string
@embed("schema/002_email.sql") let m002: string

sql.migrate(db, &[
    sql.migration(1, "users", m001),
    sql.migration(2, "email", m002),
])?
```

- `migrate` creates `deox_migrations (version, name, sum, applied)` if
  it is missing, and applies, in order, each migration whose version
  is not in it, each in its own transaction with its row, so a failure
  leaves the database at the last version that worked and says which
  one failed and why.
- A migration is SQL text of one or more statements; `migrate` splits
  it with the driver's rules, which is what step 3 adds to
  `DriverConn` (SQLite refuses a text of several statements today).
- An applied migration whose text has changed, by its SHA-256, is an
  error, `migration 2 (email) was changed after it was applied`; so
  is a database at a version the list does not have, which a program
  older than its database meets.
- No down migrations. A rollback is a new migration forward, which is
  what one does in production anyway; a down that was never run is
  the one that fails.
- `@embed` already puts the files in the binary. A list written by
  hand is what keeps the order an order; there is no directory scan.

## Queries bound to their types

```
struct ByEmail { pub email: string }

let user_by_email = sql.query[ByEmail, User]("select user_id, name, email from users where email = :email")

let u = user_by_email.one(db, ByEmail{ email: "ada@example.com" })?
let all = users_named.all(tx, ByName{ name: "ada" })?
```

- `sql.Query[P, R]` holds the text and nothing else, so a package-level
  `let` of one is static data. `one` returns an `R` or an error of
  kind `NoRows`, `optional` an `Option[R]`, `all` a `List[R]`, `rows`
  the rows to scan one at a time, `exec` an `ExecResult`. Each takes a
  `Conn` or a `Tx`.
- A query with no parameters takes `sql.NoParams`, an empty struct;
  one that returns no rows, `sql.NoRow`.
- `q.check(db)` prepares the statement on `db` and compares: every
  parameter of the statement is a field of `P`, every field of `R` is
  a column of the statement, and no two columns have one name. Each
  mismatch is a line of the error, with the edit that fixes it: `the
  query returns no column email, which field User.email reads: select
  it, or tag the field with the column's name`.
- `sql.check_all(db, &[q1.checker(), q2.checker()])` runs every check
  and reports every failure, for the one test a program has for its
  queries:

```
@test fn queries_fit_the_schema() -> Result[(), sql.Error] {
    let db = sqlite.open_memory()?
    sql.migrate(db, &schema)?
    sql.check_all(db, &[user_by_email.checker(), users_named.checker(), insert_user.checker()])?
    return Ok
}
```

The check reads names, not types. SQLite has no column types to
compare. PostgreSQL has them, and its driver already reads each
column's type in the statement's description; comparing them to the
fields is an open question below.

## Errors

The bounds refuse a field `sql` cannot bind or read where the call is
written, as `scan`'s do today, with the message of a union bound. The
rest are `sql.Error`s of kind `Arguments` or `Column`, each naming the
parameter or column, the struct and its field, and saying what to
change. There is no new checker error.

## How it would be built

Each step is one pull request, with its own tests:

1. **Structs going in.** `exec_struct[T]` and `query_struct[T]` on
   `Conn`, `Tx` and `Stmt`, over one reflective function that binds
   each parameter the statement names from its field. Tests, in
   std/database/sqlite: a struct inserted and read back by `scan`,
   NULL for `None`; a field the statement does not name, left out; a
   parameter no field gives, an error of kind `Arguments` naming both;
   the same struct through a `Tx` and a `Stmt`; the tag naming the
   parameter.

   *Done.* `exec_struct[T]` and `query_struct[T]` on `Conn` and `Tx`,
   and on `Stmt` without the text, sit in std/database/sql/bind.dx over
   one reflective `bind_struct`. It asks the driver where each field's
   name is, `param_index`, so it works over any driver that knows
   names, SQLite's `:`, `@` and `$` among them; then every parameter
   left unbound is an error, `parameter 2 of the statement is given by
   no field`, which a `?` meets too, and so is a parameter two fields
   name. The bound is `scan`'s union. The message cannot name the
   struct, since the `T.name` docs/reflection.md shows is not built,
   nor the parameter, since `DriverStmt` has no
   way to ask a parameter's name; each is a line in a later step if a
   driver method is added. Tested in std/database/sqlite by
   `structs_bind_named_parameters`, `structs_bind_through_a_tx_and_a_stmt`,
   `structs_bind_decimals_and_times` and
   `a_parameter_no_field_gives_is_an_error_of_kind_arguments`, under
   both backends.
2. **`:name` in deox-postgres.** In that repository: the rewrite, and
   `param_index` by name. Tests: its unit tests for the lexer, strings,
   `E''` strings, quoted identifiers, dollar quotes, comments and `::`
   among them; `scripts/server-test.sh` running step 1's struct
   through a real server.

   *Done,* in deox-postgres
   ([poolpOrg/deox-postgres#1](https://github.com/poolpOrg/deox-postgres/pull/1)).
   `prepare` sends `rewrite`'s text, in which each `:name` is `$n`, and
   the `Statement` keeps the names for `param_index`. A text written
   with `$1` keeps the old rule: `"1"` names `$1`. A text that mixes
   the two is an error of kind `Arguments`, `the query has both :a and
   numbered parameters such as $1: write them all as :name, or all as
   $1, $2, ...`. The `E` of an `E''` string counts only where it starts
   a word, and a `$` inside an identifier (`a$1`) starts nothing, as in
   PostgreSQL's lexer. One case is left as sqlx leaves it: an array
   slice written `a[lo:hi]` reads `:hi` as a name, so it is written
   `a[lo : hi]`. Tested by `named_parameters_become_numbered`,
   `names_in_strings_and_comments_are_left_alone` and
   `names_and_numbers_together_are_refused` on the lexer, and by
   `a_struct_binds_names_through_the_driver`, which runs a
   `query_struct` against the test's own server and reads the text and
   values it was sent, under both backends. `cmd/pgtest` adds step 1's
   structs in and out and both errors to the session that
   `scripts/server-test.sh` compares. That script was not run where
   this was written, which has no PostgreSQL server.
3. **Migrations.** `sql.migrate` and `sql.migration`, and a
   `DriverConn.split` for texts of several statements, in sqlite and
   deox-postgres. Tests against SQLite and, in deox-postgres's server
   test, PostgreSQL: a fresh database brought to the last version; a
   second run that does nothing; a failing migration leaving the one
   before it applied; a changed migration and a database newer than
   the list refused.

   *Done* in deox, std/database/sql/migrate.dx: `migrate` and
   `migration`, over a new `DriverConn.split(text) -> Result[List[string],
   Error]` that every driver implements. SQLite's cuts at each `;` after
   which `sqlite3_complete` says the statement is whole, so a `;` in a
   string, a comment or a trigger's body cuts nothing, and drops pieces
   that are only spaces and comments. The table is `deox_migrations
   (version bigint primary key, name text not null, sum text not null,
   applied timestamp not null default current_timestamp)`: the database
   writes `applied`, so `sql` reads no clock, and the row is inserted with
   `$1`, `$2`, `$3`, which SQLite and PostgreSQL both take. Before
   anything is applied, the list is checked to be in increasing order,
   and each recorded row against it: a version the list does not have,
   `the database is at migration 2 (email), which the list does not
   have`, and a sum that differs, `migration 1 (users) was changed after
   it was applied`, are errors of kind `Arguments` that say what to do.
   A failing migration keeps its error's kind, code and SQLSTATE, and its
   text says `migration 2 (broken) failed, and the database is at the one
   before it: ...`. Tested in std/database/sqlite by
   `migrations_bring_a_fresh_database_to_the_last_version` (a trigger, a
   `;` in a string and in a comment, a second run that does nothing),
   `a_failing_migration_leaves_the_one_before_it_applied` and
   `a_changed_migration_and_a_newer_database_are_refused`, under both
   backends. The PostgreSQL half, its `split` and the server test, is
   [poolpOrg/deox-postgres#2](https://github.com/poolpOrg/deox-postgres/pull/2):
   until it is merged, deox-postgres does not build against this std,
   since its connection lacks `split`.
4. **`sql.Query[P, R]` and its check.** Tests: each form against
   SQLite; `check` passing, and failing on a missing column, a
   parameter no field gives and a duplicated column name, each
   message tested; `check_all` reporting all of them; the same in
   deox-postgres's server test.

   *Done* in deox, std/database/sql/query.dx. `Query[P, R]` holds its
   text, and `one`, `optional`, `all`, `rows` and `exec` take a `Db`,
   an interface whose one method, `statement(text)`, gives the
   connection's kept statement for a text, and which `Conn` and `Tx`
   implement: generic bounds have no union of types outside
   `fields[...]`, so an interface is what takes either. `checker()`
   reads the names out of `P` and `R` where the types are known and
   returns a `Checker` that is not generic, which is what lets
   `check_all` take a slice of them. A duplicated column is reported
   only when a field of `R` reads its name: a join may return two `id`s
   that the row does not read. A query that does not prepare, a missing
   table, is a failure too, its text the database's. The messages
   cannot name the struct (`T.name` is not built) nor the parameter
   (`DriverStmt` cannot ask a parameter's name), as in step 1. Tested in
   std/database/sqlite by `queries_run_bound_to_their_types` (each form,
   `NoParams`, `NoRow`, through a `Conn` and a `Tx`) and
   `a_check_finds_what_does_not_fit` (a missing column, a parameter no
   field gives, a duplicated column, a missing table, each message, and
   `check_all` reporting all four), under both backends. The server
   test half is
   [poolpOrg/deox-postgres#3](https://github.com/poolpOrg/deox-postgres/pull/3).
5. **The website and the docs.** The backend persona's "not yet a
   fit" line, which still names JSON into structs (done by #8), says
   what this is and is not, and SPEC's `sql` paragraph gains steps 1,
   3 and 4. Each earlier step moves its own semantics into SPEC.md as
   it lands; this one is htdocs/.

   *Done.* The backend persona in htdocs/personas.html says "not a fit
   if you want an ORM, and none is planned", names what there is and
   what is left out, and links here; a claim shows `sql.migrate` and
   `sql.query[P, R]` with `check_all` in a test, from
   htdocs/snippets/backend.dx, which htdocs/check.py checks with the
   compiler. SPEC's `sql` paragraph gained steps 1, 3 and 4 as each
   landed. What this sketch leaves open, the open questions below, is
   for issues of its own if a program needs it.

## Open questions

- **Types in the check.** PostgreSQL's description gives each column's
  type and each parameter's. Comparing them to the fields would catch
  a `text` column read into an `int` before it runs. It needs a
  `DriverStmt` method for a column's type, which every driver then
  implements, and a table from each dialect's types to deox's. Not
  needed for step 4; worth it after.
- **NULL in the check.** Whether a column may be NULL is in
  PostgreSQL's catalogue for a column of a table, not for an
  expression, and in SQLite nowhere a statement shows. A field that is
  not an `Option` reading a nullable column is the most common bug a
  check by types would still miss.
- **Joins into nested structs.** `scan` reads a flat row. A `User`
  with its `Address` would need a prefix rule (`address_city` into
  `address.city`) or a tag per nested field. Ecto and sqlc both answer
  with a flat struct per query, which is what this does until a
  program shows the need.
- **A pool.** `sql` has none, and a server that serves concurrently
  wants one. It is a separate question from this one, and a separate
  issue if it is wanted.
- **The names of the forms.** `exec_struct` says what it takes; `exec_from`
  and sqlx's `NamedExec` are the alternatives. Not blocking: it is
  renamed in one place before it is used.
