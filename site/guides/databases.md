# Databases

Flint connects to PostgreSQL, MySQL, MariaDB, SQLite and ClickHouse. You can browse schemas, run queries in persistent SQL consoles, read visual query plans, look up past statements, and edit Postgres rows by primary key.

## Connections

Open the Databases view (`⛁` on the activity bar) and add a connection, or run "New Database Connection…" from the command palette.

| Field | Meaning |
|---|---|
| Driver | PostgreSQL, MySQL / MariaDB, SQLite or ClickHouse |
| Name | A label for the connection |
| Database file | SQLite only: the full path of the file (`~/` works). Flint opens files, it doesn't create them. The server fields below, the password and TLS don't apply |
| Host, Port | The server. The port defaults to the driver's usual port: 5432 for PostgreSQL, 3306 for MySQL and MariaDB, 8123 for ClickHouse (8443 with TLS). ClickHouse is reached over its HTTP interface, so enter the HTTP port, which is also the one to change behind a proxy or a custom setup |
| Database | Optional default database. Without it, Flint uses `postgres` (ClickHouse: `default`). MySQL has no default: pick a database in the console |
| User, Password | The password is stored in the macOS Keychain, never in a file |
| TLS | Encrypts the connection and verifies the server certificate and host name |
| Don't verify certificate (insecure) | Keeps encryption but skips verification |
| Read-only | Flint refuses statements that modify data, and asks the database to refuse them too. See [Read-only connections](#read-only-connections) |

**Test** checks the connection before you save it.

Older versions could also reach ClickHouse over the native protocol (ports 9000 and 9440). Flint now uses HTTP only. Saved native connections move to the HTTP port (8123, or 8443 with TLS) the first time Flint starts, and a notice lists what changed. A native connection on a custom port moves to the default HTTP port: edit it if your HTTP port differs. Flint keeps the old file as `connections.json.native-backup` next to `connections.json`.

> **Warning:** "Don't verify certificate (insecure)" means anyone between you and the server can read the traffic. Use it only for self-signed certificates or private certificate authorities.

## Read-only connections

Flint checks each statement and refuses anything that isn't a read. It also turns on the engine's own protection, which catches what a look at the text can't, such as a function that writes:

| Engine | Protection |
|---|---|
| PostgreSQL | the session is read-only |
| MySQL, MariaDB | `SET SESSION TRANSACTION READ ONLY` before every statement |
| SQLite | the file is opened read-only, and no other file can be attached |
| ClickHouse | `readonly=1` |

In MySQL this mode protects tables, not the server's files or settings. Flint refuses `INTO OUTFILE`, `INTO DUMPFILE` and `/*! … */` comments by their text, but a stored function that changes a global setting still could.

> **Tip:** For a database that matters, also connect as a user that has only `SELECT`. That holds whatever the client does.

## Browsing

Under each connection, a **Databases (N)** node lists every database on the server, as in pgAdmin. Postgres leaves out templates and marks databases you can't connect to with a red cross. ClickHouse and MySQL list what `SHOW DATABASES` returns. A SQLite file has one database, `main`.

Expanding a database opens a separate connection to it (same host, user and password) and shows its schemas and their objects. Flint closes connections to non-default databases after a minute of inactivity, and right before a statement that modifies the server (such as `DROP DATABASE`), so its own idle connections don't block it.

Inside a schema, objects are grouped by type (Tables, Views, Materialized Views, Foreign Tables, Functions, Procedures, Aggregates, Sequences), each with a count; a schema that holds only functions is listed too. ClickHouse, MySQL and SQLite have no schema level: their groups hang directly under the database. An expanded table shows Columns, Keys and Indexes (on ClickHouse, the primary key and data skipping indexes), and an icon before a column says that it belongs to the primary key, a foreign key, a unique key or an index, with the definitions on hover. A key is listed by its columns, a foreign key also with the table it points at; an index that only backs a key is not listed again. On PostgreSQL older than 11 the tree lists tables and views only.

Double-click a function or procedure (or choose **Call…** from its context menu) to open a SQL console with a call template: fill in the arguments and run it yourself.

## SQL consoles

A SQL console is a scratchpad: it saves automatically and is still there after a restart. Open one with `⌘N`, from the `+` menu in the tab bar, or from the Scratchpads view (`✎`).

- Pick the connection and the database at the top. The console remembers your choice.
- `⌘↵` runs the statement under the cursor, or the selection.
- Autocompletion uses the selected database's schema.
- Results appear in a table that handles up to 200,000 rows, with export to TSV or JSON.
- When a statement fails (or the connection does), **Ask agent** under the error puts the statement, the error, the database type and name, whether the connection is read-only and the names of up to 100 tables (the ones the statement uses first) in the agent chat's draft; "Ask Agent about Query Error" in the palette does the same and `⌥`-click sends right away. The host, user, password and the connection's name are never included, passwords in the statement (`PASSWORD '…'`, `IDENTIFIED BY '…'`) are redacted, and the agent is asked not to change data or schema without asking you.

## Query history

Every statement you run is recorded per connection and database, including failed ones, EXPLAINs and edits made from the results table, with its start time, duration, row count and error.

Open it with **History** in the console or `⇧⌘H`. The list is newest first and has a fuzzy filter and an **All databases** toggle.

| Key | Action |
|---|---|
| `↵` | Insert the statement into the editor |
| `⌘↵` | Run it again |
| `⌘C` | Copy it |

Flint keeps the last 5000 statements per connection. Passwords in `CREATE/ALTER ROLE … PASSWORD '…'`, `SET PASSWORD` and `IDENTIFIED … BY '…'` (ClickHouse, MySQL) are masked; everything else is stored as written. Use "Clear History…" to remove the history of a connection.

## EXPLAIN

Run **Explain** (`⇧⌘E`) or **Analyze** (`⇧⌘A`) from the console toolbar or the palette.

### PostgreSQL

The plan is shown as an expandable tree. Each node shows its type, relation, index, cost, estimated and actual rows, loops, time, buffers and filter, with a bar for its share of the total (self time with Analyze, self cost otherwise). Click a node for details such as conditions, sort keys and buffers.

Flint warns you about:

- a sequential scan reading at least 10,000 rows (without Analyze: at least 10,000 estimated rows or a cost of at least 2500);
- a row estimate that is off by 10x or more;
- a sort or hash that spills to disk.

Analyze always runs the statement inside a transaction that is rolled back afterwards. For anything other than a plain `SELECT` (for example `DELETE`, `WITH … UPDATE` or `SELECT … INTO`), Flint asks you to confirm first, and on a read-only connection it refuses. EXPLAIN accepts one statement at a time.

### ClickHouse

Explain runs `EXPLAIN PLAN indexes = 1`, and Analyze runs `EXPLAIN PIPELINE`. Neither executes the query. The tree is built from the indentation of ClickHouse's output, on a best-effort basis.

### MySQL and MariaDB

Explain shows MySQL's `EXPLAIN FORMAT=TREE` or MariaDB's `EXPLAIN FORMAT=JSON` as a tree, on a best-effort basis and without warnings. Analyze (`EXPLAIN ANALYZE`, in MariaDB `ANALYZE FORMAT=JSON`) runs the statement to measure it, so Flint accepts only statements that read.

### SQLite

Explain runs `EXPLAIN QUERY PLAN`. SQLite can't measure a run, so there is no Analyze.

## MySQL and MariaDB specifics

- **One statement per run.** Each run stands on its own: a temporary table or a `SET` doesn't carry over to the next one, and Flint refuses `BEGIN` or `START TRANSACTION`, because nothing could follow it.
- **Pick the database** next to the connection. `USE` is refused.
- **Exact values.** `BIGINT` values beyond JavaScript's safe range and all `DECIMAL` columns are shown as exact text.
- **Cancel** stops the query on the server (`KILL QUERY`), not just in Flint. The same happens when the row limit cuts a result short.
- **Procedures and triggers.** `⌘↵` splits at every `;`. Select the whole `CREATE PROCEDURE … END` to run it. `DELIMITER` belongs to the `mysql` client; leave it out.

## SQLite specifics

- Flint opens the file for each statement and holds no lock in between, so your application can keep using it.
- **Values are shown as stored.** SQLite has no date type: a `DATETIME` column shows the text or number that is in the file.
- **Several statements** run together when you select them all, including `BEGIN … COMMIT`. The result is the last statement's. A `BEGIN` on its own is refused.
- **Foreign keys** aren't checked unless you ask, which is SQLite's default. Select `PRAGMA foreign_keys = ON;` together with the statement that needs it.
- **Triggers:** select the whole `CREATE TRIGGER … END` to run it.
- Encrypted databases (SQLCipher) aren't supported.

## ClickHouse specifics

Flint talks to ClickHouse over HTTP and streams rows as they arrive, so the row limit also stops the transfer.

- **Exact values.** `UInt64`, `Int64` and larger integers beyond JavaScript's safe range, and all `Decimal` columns, are shown as exact text, never rounded. Decimals keep their scale (`1.50`, not `1.5`).
- **Dates and times** show their zone: `DateTime('Europe/Warsaw')` as `2024-01-02 03:04:05 +01:00`; columns without a zone use the server's.
- **Arrays, maps and tuples** are shown as JSON. `NULL` is `NULL`.
- **Consoles keep a session.** `SET` and temporary tables carry over between the statements of one console, and are separate per console. The server forgets an idle session after an hour.
- **Cancel** stops the query on the server (`KILL QUERY`), not just in Flint. The same happens when the row limit cuts a result short.
- **Read-only connections** also ask the server to refuse writes and setting changes (`readonly=1`).
- **Errors** show the server's code and message, including errors that happen after the first rows arrived.
- A statement with its own `FORMAT` clause can't be shown; remove the clause.
- The password is sent in a request header, never in the URL. With TLS, Flint uses the system's root certificates.

## Editing results (PostgreSQL)

When every table-backed column of a result comes from a single table that has a primary key, and all key columns are in the result, the cells become editable.

1. Double-click a cell, or press `↵` or `F2`. The editor matches the column type: text, numbers with validation, booleans as a list, JSON in a multi-line field with validation, and a NULL toggle.
2. **+ Row** adds a row (columns you leave empty get their DEFAULT). **− Row** or `⌘⌫` marks a row for deletion.
3. Your changes stay local and highlighted. **Revert** discards them.
4. **Submit…** shows the generated SQL. **Apply** runs the `UPDATE`, `INSERT` and `DELETE` statements by primary key in a single transaction.

If an `UPDATE` or `DELETE` doesn't hit exactly one row, everything is rolled back. Values are always sent as parameters.

These stay read-only: computed and `GENERATED ALWAYS AS IDENTITY` columns, arrays, `bytea`, join results, views without a key, every result on a read-only connection, and all results of the other engines.

## Where data is kept

Connection profiles are stored without passwords; passwords are in the Keychain and are deleted together with the connection. See [Files and data](../reference/files-and-data.md).

## Related

- [Explore a database](../use-cases/explore-a-database.md)
