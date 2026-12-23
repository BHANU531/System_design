[← System Design](../../README.md) · Design principle 01

# Write-ahead logging in Go

**If the app crashes right after it says “saved,” can it keep that promise?**

Imagine a Go map with 50,000 updates per second and a snapshot every minute. At second 20, I change Bhanu’s score from 100 to 500. At second 45, the process crashes. Loading the last snapshot brings back 100.

A write-ahead log (WAL) gives me a small, durable record of each change between snapshots. This lab uses one JSON line per operation so I can open the file and see exactly what survived.

## Try it in two minutes

Use Go 1.22 or newer on macOS or Linux. From the repository root, run these commands in a terminal.

```sh
cd design-principles/01-wal
go run .
```

Type these commands into the running program.

```text
SET Bhanu 100
SET Ravi 200
SNAPSHOT
SET Bhanu 500
DELETE Ravi
SET Bhanu 700
CRASH
```

The program exits deliberately. An exit status of 2 is expected. Before restarting, predict which keys will come back.

Inspect the two files in your terminal, then restart the program.

```sh
cat wal-data/snapshot.json
cat wal-data/wal.jsonl
go run .
```

Now ask the program for both values.

```text
GET Bhanu
GET Ravi
EXIT
```

<details>
<summary>Check your prediction</summary>

On a fresh run the snapshot covers changes 1 and 2. The program replays three later changes.

| Recovery step | Bhanu | Ravi |
| --- | ---: | ---: |
| Load snapshot | 100 | 200 |
| Replay SET Bhanu 500 | 500 | 200 |
| Replay DELETE Ravi | 500 | missing |
| Replay SET Bhanu 700 | 700 | missing |

The two answers are **700** and **(missing)**. The deletion needs a log record too. Otherwise Ravi would reappear after restart.

</details>

## What makes recovery work?

1. **Write.** Append a numbered operation to the log and call `Sync()`. Only after that succeeds does the program change the map and print `OK`.
2. **Checkpoint.** Pause writes, save the map and its last operation number to a temporary file, sync it, rename it into place and sync the directory. Only then can the program clear the covered log.
3. **Restart.** Load the snapshot and replay newer records in order. If a crash left an unfinished final line, remove that fragment before accepting new writes. A malformed complete JSON line stops recovery.

The program takes a snapshot every 100 changes by default. Try `go run . -every 3` to see automatic snapshots sooner. Use `-every 0` for manual snapshots only. To try a fresh directory without touching the first one, run `go run . -dir wal-data/round-two` and reuse that flag on restart.

## When would I use this idea again?

For an AI task runner, I could record a pending task before accepting it and record completion after the work finishes. After a crash, I can find unfinished tasks. If an email went out just before the process crashed, a retry might send it twice. That step needs its own duplicate protection.

The trade-off here is one disk sync per write and a pause for each snapshot. The 50,000 updates per second describe a hypothetical workload. I haven’t benchmarked that rate. For a real project, I would first consider an existing durable store.

## Explore the code

- [main.go](main.go) handles commands and the deliberate process exit.
- [store.go](store.go) implements the write, checkpoint and recovery paths.
- [store_test.go](store_test.go) exercises restart, partial writes, deletes, file locking and errors.

```sh
go test -v ./...
```

This single-process exercise uses plain text and one writer per data directory. Use sample data. It demonstrates process crashes and assumes a working local filesystem. It has no replication, multi-key transactions or protection against disk loss. PostgreSQL uses its own WAL format for [physical replication](../../02-read-replicas.md).
