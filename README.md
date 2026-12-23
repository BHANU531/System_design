# System Design — Learning by Breaking Things

An engineering journal about understanding systems through hands-on experiments. Rather than memorizing definitions, I run experiments, predict outcomes, inspect failures and investigate why they happen.

## Chapters

1. [Database internals](#chapter-01--database-internals)
2. [Read replicas — I saved my profile. Why did the old bio come back?](02-read-replicas.md)
3. [Sharding — I added a sixth server. Where did my user go?](03-sharding.md)

## Design principles worth implementing

**[01 · Write-ahead logging in Go](design-principles/01-wal/)** — Build a small key-value store, crash it after a successful write, and recover the latest values from a snapshot and log.

## Chapter 01 — Database internals
*December 21, 2026 · PostgreSQL 16*

### 1. Running PostgreSQL in Docker

I started a PostgreSQL container with a named volume. The important discovery was that a container and its data have different lifecycles: removing the container need not remove the volume. Initialization credentials only apply when the data directory is empty.

```bash
docker exec -it social-db psql -U admin -d socialnetwork
```

### 2. Can a database reject my design?

I created a users table without constraints, inserted two rows with the same ID, and tried to add a primary key. PostgreSQL rejected it. After correcting the duplicate, I added the primary key, unique email constraint and non-null username.

```sql
CREATE TABLE users (
    id INTEGER PRIMARY KEY,
    username VARCHAR(100) NOT NULL,
    email TEXT UNIQUE,
    password_hash TEXT
);

CREATE TABLE profiles (
    user_id INTEGER PRIMARY KEY
        REFERENCES users(id) ON DELETE CASCADE,
    bio VARCHAR(150),
    profile_picture TEXT,
    date_of_birth DATE
);
```

The shared primary key prevents multiple profiles for one user. The foreign key prevents orphan profiles. It does not guarantee every user has a profile.

### 3. Deleting a user without committing

I opened two terminals connected to the same database.

```sql
BEGIN;
DELETE FROM users WHERE id = 1;
SELECT * FROM profiles;
```

The profile disappeared in my first terminal, but the second terminal still saw the committed data. After ROLLBACK, both records were visible again.

**Takeaway:** Cascading changes participate in the same transaction. Atomicity and isolation are different guarantees: all-or-nothing changes versus controlled concurrent visibility.

### 4. A snapshot is not a copy of the database

In terminal B, I started a Repeatable Read transaction and selected users. Terminal A then updated both the username and profile bio and committed. Even my first query of profiles in terminal B returned the older bio.

```sql
BEGIN ISOLATION LEVEL REPEATABLE READ;
SELECT * FROM users;
-- Another session commits changes.
SELECT * FROM profiles;
COMMIT;
```

The snapshot applies across tables and is established by the first non-transaction-control statement that requires one. PostgreSQL does not copy all tables when a transaction begins.

### 5. Inspecting MVCC

```sql
SELECT xmin, xmax, id, username FROM users;
SELECT pg_current_snapshot();
```

During an uncommitted update, the writer saw a new row version while the other session saw the older committed version. In one experiment, the old version had xmin 758 and xmax 759; the new version had xmin 759 and xmax 0.

```mermaid
flowchart LR
    A["Old version: xmin 758"] --> B["New version: xmin 759"]
    R["Other reader"] --> A
    W["Writer 759"] --> B
```

This is a conceptual version diagram, not a literal storage layout. xmin identifies the inserting transaction; xmax can indicate a deleting/updating transaction or a lock. Visibility also depends on transaction status and snapshot metadata. VACUUM can reclaim obsolete versions once no relevant snapshot needs them.

### 6. Two transactions, one row

I expected two updates to different columns to be independent.

| Terminal A | Terminal B |
| --- | --- |
| BEGIN | BEGIN |
| Update email on row 1 | Update username on row 1 |
| Holds row lock | Waits |
| COMMIT | Update resumes under Read Committed |

PostgreSQL coordinates conflicting writes at row level, not column level. Ordinary SELECT queries can still read visible committed versions.

### 7. Why Repeatable Read rejected my update

I repeated the experiment with terminal B using Repeatable Read. Once terminal A committed, terminal B returned:

```text
ERROR: could not serialize access due to concurrent update
```

The key discovery: UPDATE establishes its snapshot before waiting for the conflicting row lock. After the first transaction commits, the replacement version is outside the second transaction's snapshot.

**Production takeaway:** Handle SQLSTATE 40001 by retrying the entire transaction with a fresh snapshot, including the reads and decisions that led to the write. Use bounded retries and avoid repeating non-idempotent external side effects.

## [Chapter 02 — Read replicas](02-read-replicas.md)

A profile update succeeds, but the next read shows the old bio. Follow the write from Spring Boot to PostgreSQL, estimate how long a replica takes to catch up, and size the read pool for a failure.

## [Chapter 03 — Sharding](03-sharding.md)

Trace one profile across six servers. See how fixed buckets reduce data movement and how change data capture preserves edits during a migration. Then [choose a shard key and handle a viral post](03-sharding.md#choosing-a-shard-key). [Quick revision](03-sharding.md#quick-revision)

## Coming next

- Deadlocks and consistent lock ordering
- Serializable isolation and write skew
- Triggers and transactional side effects
- Indexes and query execution plans
- Consistent hashing and cross-shard transactions

## References

- [PostgreSQL transaction isolation](https://www.postgresql.org/docs/16/transaction-iso.html)
- [PostgreSQL MVCC](https://www.postgresql.org/docs/16/mvcc.html)
- [PostgreSQL constraints](https://www.postgresql.org/docs/16/ddl-constraints.html)

*This is a learning journal, not a production-ready social network schema. Example credentials and live database data are intentionally excluded.*
