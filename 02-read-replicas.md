[← System Design · Learning by Breaking Things](README.md)

# I saved my profile. Why did the old bio come back?

*Chapter 02 · PostgreSQL 16 · Read replicas*

[Jump to quick revision on consistency and read routing](#quick-revision)

My profile says “Software Engineer.” I change it to “Senior Software Engineer,” hit **Save**, and get a success message. When I refresh, the old bio is back. A second later, the new one appears.

My first instinct would be to check whether the update committed. In a system with read replicas, I’d ask one more question. **Which database answered the refresh?**

## One write, two different answers

A read replica is a copy of the database that can serve read queries on another server. In this example, Spring Boot sends writes to the primary and routes ordinary profile views to a replica.

Here’s a possible timeline with asynchronous replication. The timings are illustrative.

```mermaid
sequenceDiagram
    participant App as Spring Boot
    participant P as Primary
    participant R as Read replica
    App->>P: Update the bio
    P-->>App: 0 ms · Commit confirmed
    App->>R: 50 ms · Read the profile
    R-->>App: Software Engineer
    P-->>R: WAL records arrive
    R->>R: 100 ms · Replay the commit
    App->>R: 150 ms · Read again
    R-->>App: Senior Software Engineer
```

The primary saved the change. The replica hadn’t applied it when the first read arrived. That delay is **replication lag**.

For the edit screen, I can use `RETURNING` to get the new bio as part of the update. Spring Boot can send that result to the user once the transaction commits.

```sql
UPDATE profiles
SET bio = 'Senior Software Engineer'
WHERE user_id = 1
RETURNING user_id, bio;
```

That saves an extra round trip. A refresh is a separate request, though. If the author must see the change immediately, I’ll route that read to the primary too. Other visitors can use a replica if a brief delay is acceptable.

## How does the replica catch up?

PostgreSQL physical replication starts with a base copy. The primary then streams records from its **write-ahead log (WAL)**. The replica replays those changes in order. It doesn’t have to run my original SQL again.

The distinction that made this click for me was the difference between **saved on disk** and **visible to a reader**.

- **Asynchronous replication** lets the primary confirm a commit before a replica has received it. If the primary is permanently lost, a promoted replica may be missing an acknowledged write.
- **Synchronous replication** with `synchronous_commit = on` and synchronous standbys configured waits for the required standbys to persist the WAL. Replay can still be pending.
- **`remote_apply`** waits for those standbys to replay the commit too. This adds write latency. Other replicas can still lag.

## What happens when one replica falls behind?

Suppose our feed allows two seconds of staleness. One replica is 45 seconds behind. I’d stop routing feed reads to it, keep replication running, and check whether the backlog is shrinking.

On the primary, this query shows each directly connected standby’s reported progress.

```sql
SELECT application_name, state, sync_state,
       pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn) AS bytes_behind,
       replay_lag
FROM pg_stat_replication;
```

`bytes_behind` estimates the remaining work. `replay_lag` measures recent delay and can become null on an idle, caught-up system. It won’t tell me how long recovery will take.

**Try it.** A replica is 600 MB behind. The primary generates 100 MB of WAL every second. The replica can replay 120 MB per second. How long until it catches up?

<details>
<summary>Check the calculation</summary>

Every second, 100 MB of new work arrives. That leaves 20 MB/s to clear the backlog. At steady rates, 600 ÷ 20 gives **30 seconds**. At exactly 100 MB/s, the backlog would stay at 600 MB.

</details>

## Can the other replicas carry the load?

This is where my first design broke. Three replicas could easily handle 9,000 reads per second, until I had to take one out of rotation.

Assume even traffic and a tested limit of 4,000 reads per second per replica.

| Replicas deployed | Healthy after one failure | Reads per second on each survivor |
| ---: | ---: | ---: |
| 3 | 2 | 4,500 · overloaded |
| 4 | 3 | 3,000 · within capacity |

A connection pool can limit concurrent work. It can’t absorb a sustained shortfall of 1,000 reads every second. I’d choose four replicas for this workload so one can fail or fall behind without overwhelming the others. That’s **N+1 redundancy**.

If the primary fails, the problem changes. Before allowing writes on a promoted standby, the failover system must prevent the old primary from accepting writes. Otherwise, the two servers can accept conflicting updates.

I now ask **how stale each read can be** before choosing where to send it. Then I check **how much traffic the remaining servers can handle** if one drops out.

## Quick revision

**How fresh does this read need to be?** I ask that before deciding where Spring Boot sends a query.

### Three promises to remember

- **Eventual consistency** — If updates stop and replication keeps working, the replicas eventually agree with the primary. “Eventually” gives me no deadline.
- **Read your writes** — After I save my bio, my next read must show that update or a newer one. Other visitors might still see the old bio.
- **Monotonic reads** — Once I’ve seen version 12, refreshing shouldn’t take me back to version 10, even if a different replica answers. This applies even when someone else made the edits.

### Where would I send the request?

| Request | Route | Reason |
| --- | --- | --- |
| Save a profile edit | Primary | The primary accepts writes. |
| Refresh my profile after saving | Primary or a replica that has replayed my commit | I expect to see my edit. |
| Browse a feed | Replica within the feed’s freshness limit | A small delay is acceptable. |
| Reserve the last item at checkout | Primary, using one conditional update | Two buyers could both see the same item in stock if checking and reserving are separate. |
| Run yesterday’s report | Replica caught up through the reporting cutoff | The report needs every change through that cutoff. |

**Quick check.** After a profile edit, Spring Boot routes my reads to the primary for five seconds using a Redis flag. The replica takes ten seconds to apply the edit. I refresh at second seven. What could I see?

<details>
<summary>Reveal the answer</summary>

I could see my old bio. The flag expired two seconds ago, and the replica still needs three more seconds. **A timer estimates freshness.** For a simple guarantee, send my profile reads to the primary.

If I want to use a replica, I can save a WAL position (LSN) from the primary just after the commit. I can then start a fresh read on a replica that has replayed at least that position on the same replication history. If I can’t verify that, I use the primary.

</details>

---

### PostgreSQL 16 references

[Streaming replication](https://www.postgresql.org/docs/16/warm-standby.html#STREAMING-REPLICATION) · [Commit settings](https://www.postgresql.org/docs/16/runtime-config-wal.html#GUC-SYNCHRONOUS-COMMIT) · [Replication statistics](https://www.postgresql.org/docs/16/monitoring-stats.html#MONITORING-PG-STAT-REPLICATION-VIEW) · [Failover](https://www.postgresql.org/docs/16/warm-standby-failover.html)
