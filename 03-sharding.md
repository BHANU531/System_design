[← System Design](README.md) · [Previous chapter · Read replicas](02-read-replicas.md)

# I added a sixth server. Where did my user go?

*Chapter 03 · Sharding and live migration* · [Quick revision](#quick-revision)

User 10,001 has a profile on server B. I add a sixth server and change one number in my routing code. Suddenly the same lookup goes to server F, which has never seen that user.

The profile is still on B. **Changing the routing rule took one line. Moving the data takes a plan.**

## When would I shard?

[Read replicas](02-read-replicas.md) can take profile views off the primary. If a single primary struggles to store the data or sustain the writes, **sharding** lets different servers own different subsets of the data.

I’d check peak writes per second, P95 latency, CPU, disk I/O, storage growth and which keys get the most traffic. If only storage is tight, expanding the disk might buy enough time. If one query dominates CPU, I’d inspect its execution plan first.

### Three things to remember

- A **shard** holds a subset of the data.
- A **shard key** is the value used to decide where a row belongs. Here it’s `user_id`.
- A **shard router** uses that key and a routing rule to find the owner for a read or write.

## Why the sixth server changes everything

My first idea was **range-based sharding**. Put IDs 1–2,000 on A, 2,001–4,000 on B, and so on. It’s easy to find a user, but sequential signups all hit the newest range. That overloaded destination is a **hotspot**.

What about round robin? It can spread new signups evenly, but on the next login I’d need a record of where each user landed. I want the same key to lead me back to the same place. That’s **deterministic routing**.

For positive numeric IDs, I can use the remainder directly. Number the servers from zero, so A is 0 and B is 1.

```java
int server = userId % serverCount;
```

For other keys, I can use a stable hash and then take the remainder. Either way, changing the divisor can change the destination.

![Direct modulo sends user 10001 from B to F when the divisor changes. With fixed buckets the user stays in bucket 11 on B until migration.](images/sharding-routing.svg)

Try IDs 1 through 30. Compare each ID modulo 5 with the same ID modulo 6. **25 of the 30 IDs change destinations.** That pattern repeats every 30 consecutive IDs.

## Keep the bucket number stable

I can split routing into two decisions. First find a logical bucket, then look up its current owner.

```java
int bucket = userId % 30;
String server = ownerByBucket.get(bucket);
```

For user 10,001, the bucket is always 11 under this rule. Initially B owns buckets 6–11. Adding F changes nothing until I deliberately move a bucket and update its mapping.

This is **virtual sharding with fixed buckets**. Consistent hashing is a different way to limit movement when servers change.

### How much do we really need to move?

Five servers own six buckets each. With a sixth server, each should own five. Assume each bucket contains 10 GB.

I could redraw every range into consecutive groups of five. That moves 15 buckets. A simpler plan lets each existing server give F just one bucket.

![A transfers bucket 5, B transfers 11, C transfers 17, D transfers 23 and E transfers 29. Each of the six servers ends with 50 GB.](images/sharding-rebalance.svg)

That moves **50 GB out of 300 GB**. The other 250 GB stays put. This redistribution is called **rebalancing**.

<details>
<summary>Try it · After the move, where do users 40 and 10,001 belong?</summary>

- `40 % 30 = 10`. Bucket 10 stays on B.
- `10001 % 30 = 11`. Bucket 11 now belongs to F.

The router still uses the same divisor. Only the ownership map changed.

</details>

**Granularity** means the smallest unit I can move independently. Here that’s one 10 GB bucket. With 30 indivisible buckets, a 31st primary would have no bucket to own. I’d need to split some buckets or change the partitioning scheme. This is why teams often start with many more buckets than servers.

## What if the user edits their bio during the copy?

At 10:02 I copy the profile from B to F. At 10:05 the user changes their bio on B. If I simply switch traffic after the copy, the old bio comes back.

A consistent snapshot gives me the starting state. **Change data capture (CDC)** gives me the committed inserts, updates and deletes that follow it.

![During the bucket 11 migration, B keeps accepting writes. CDC brings the new bio to F before the router switches ownership.](images/sharding-migration.svg)

1. **Start together.** Coordinate the snapshot with the starting position of the change stream so there’s no gap.
2. **Copy.** Transfer bucket 11’s rows while B keeps committing writes. A Repeatable Read snapshot alone won’t include later edits.
3. **Catch up.** Apply the relevant committed changes in order. PostgreSQL logical decoding can turn [WAL](design-principles/01-wal/) records into changes a migration tool can filter for this bucket.
4. **Cut over.** Briefly block new writes to bucket 11 on B, finish in-flight writes, apply the remaining changes and verify the destination. Switch the router to F. Keep B from accepting writes through stale routes.
5. **Clean up.** Retire the old copy only after validation and the rollback window.

## Quick revision

| Interview question | What I’d remember |
| --- | --- |
| Does equal data mean equal load? | One popular profile can dominate requests on an otherwise balanced shard. Measure traffic per shard. |
| What protects a shard if its server fails? | Give each shard replicas in separate failure domains and plan for failover. |
| What does replication factor 3 mean here? | One primary and two replicas per shard. Six shards need 18 instances and about 1.8 TB for 600 GB of data, ignoring overhead. |
| Why use a bucket map? | It lets me choose exactly which groups of keys move when I add capacity. |
| Why pair a snapshot with CDC? | The snapshot covers the past. CDC captures edits made while the copy runs. |

**My first interview question**

What’s running out first, which queries need to stay together, and how would I move their data while users keep writing?

---

### Further reading

[MongoDB · Shard key selection](https://www.mongodb.com/docs/manual/core/sharding-choose-a-shard-key/) · [Redis Cluster · Hash slots](https://redis.io/docs/latest/operate/oss_and_stack/management/scaling/) · [PostgreSQL 16 · Logical decoding and exported snapshots](https://www.postgresql.org/docs/16/logicaldecoding-explanation.html)
