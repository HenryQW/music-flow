# Durable Lidarr scan-copy recovery

## Goal

Keep a durable record of a Lidarr private scan copy until the application has removed it safely. A process crash or a database write failure must not silently clear a cleanup hold.

## Existing behavior

The active-inspection guard blocks dismissal until cleanup and failure recording finish. It is process-local. A crash or an unrecorded cleanup failure can leave private staging without a durable Lidarr-specific hold. Ordinary source scans also create `scan-` copies; a Lidarr-only intent would not cover those copies. Older staging names do not prove ownership.

## Candidate design for review

- Commit a bounded, independent inspection intent before creating a private scan directory. If the commit fails, do not create it.
- Bind the intent to a unique operation and exact generated staging name. Keep it independent of report content and revision changes.
- After successful cleanup, retire only the exact intent. Treat cleanup, synchronization and retirement errors as holds. Check the required filesystem and SQLite durability guarantees before choosing the ordering.
- On startup, keep an unresolved intent visible even if its report is missing or malformed. Gate new scans without deleting files. Do not infer that a staging name is safe to delete.
- Provide a supported recovery path that preserves evidence and cannot acknowledge a different or newer intent. Check the displayed intent again under the same scan and database locks. Recovery must not delete staging.
- Preserve the old staging advisory. A new empty intent table does not prove that legacy leftovers are safe.

## Design review findings

The first review found that the candidate is not ready for implementation. Resolve these points in a concrete design and review it again:

- Generate a random single-component staging name before intent creation. Commit the intent first, then create that exact directory exclusively. A collision is a hold.
- Require exclusive control of private staging during inspection and cleanup. A name or inode check alone cannot exclude replacement before removal. The existing operations guide already requires other writers to stay out; this remains an explicit limit, not a verified guarantee.
- Under the scan gate, check for any intent before output checks, traversal or Lidarr draining. A new unresolved intent must stop the current traversal as well as future passes.
- Keep the service and recovery interface available while scans are held. Scheduled scans must resume after a valid acknowledgement. Startup must not turn the recoverable hold into service termination.
- Show bounded evidence for every intent independently of report decoding. Malformed intent records need an audited quarantine path that preserves the original bytes and requires explicit acknowledgement.
- Under the scan gate and a SQLite writer transaction, compare the complete intent bytes to the displayed snapshot before acknowledging it. Do not remove staging during acknowledgement. Record who acknowledged the evidence and when, within the product's existing authentication model.
- Verify directory synchronization, SQLite commit durability, migration behavior and unsupported external database writers. Preserve the existing legacy staging advisory. An empty new table cannot prove that old staging is safe.
- Keep recovery usable if staging access stalls or fails. Never hold a database writer lock while waiting indefinitely for a staging read.

## Proposed implementation for further review

A second design pass suggests an additive intent table with a bounded raw byte record. Cover both ordinary and Lidarr-triggered scan copies, because both use the same inspection path. Store a version, a random operation identifier, the single-component staging name, and any report identity as evidence. Keep the original bytes for comparison and audit. Create the database record before exclusive directory creation. Never remove an entry after a name collision.

After removing a scan copy, synchronize the affected directories before retiring the exact intent. Treat a cleanup, synchronization or retirement error as a hold. Confirm the exact ordering against the existing removal code. SQLite uses write-ahead logging and full synchronization here, but a failed commit can have an uncertain outcome. Do not claim that such an outcome always leaves a persistent hold. [SQLite describes its atomic commit assumptions](https://www.sqlite.org/atomiccommit.html); [Linux documents that a directory entry requires a separate directory `fsync`](https://man7.org/linux/man-pages/man2/fsync.2.html). Both depend on storage and operating-system behavior.

Gate every scan stage on unresolved intents. A new hold must also stop the current traversal. Keep startup and a dedicated recovery page responsive when staging access is stalled. Recovery should use a separate database connection and never read or delete staging while a writer transaction is open. Return a busy response if an active scan holds the scan gate.

A recovery preview must bind the row identifier and complete original bytes. On acknowledgement, compare that snapshot in a writer transaction, save the original bytes to an audit record, then remove only the matching intent. Preserve malformed bytes as well. The application has a shared authenticated session, not individual operator identities; audit it as an authenticated operator rather than inventing an identity. Wake the scheduled scanner after successful acknowledgement.

The proposal also requires changing the synchronous staging advisory and report page paths so they cannot block the recovery page. Examine whether a smaller isolated route can meet that requirement before moving the advisory into a background worker. Keep the legacy advisory and state its limits.

These points are a design candidate, not implemented behavior. An independent review must check all crash boundaries, connection lifetimes, startup behavior, storage assumptions and operator flows before implementation.

## Second review findings

The second independent review found that the candidate still needs a complete lock, startup and recovery design:

- Specify cleanup ordering: remove copy contents, synchronize the scan directory, remove it, then synchronize `.staging` before intent retirement. Treat unsupported directory synchronization and every error as a hold.
- On an uncertain creation commit, create no staging and stop the scan. On uncertain retirement, stop the scan; retirement is attempted only after cleanup and directory synchronization succeed. Verify both outcomes and the assumed storage guarantees.
- Treat the exclusive-writer rules for staging and the database as operational preconditions, including recovery. Root locks are advisory.
- Bind acknowledgement to a server-saved snapshot of the row identity and exact bytes. Prevent identity reuse and require the existing session and request-forgery protection. Preserve complete malformed bytes transactionally; display bounded, escaped evidence without silently discarding the rest.
- Require explicit acceptance that acknowledgement can leave staging behind. Retain the evidence and the legacy advisory.
- Account for synchronous staging and published-output checks before the web server starts. A recovery page alone cannot handle a stall there. A stalled active scan must report busy until it stops safely.
- Distinguish an active operation's own intent from an unresolved hold. Stop traversal and hint draining on failure, and keep the scheduler alive for a wake after acknowledgement.
- Specify lock order, bounded database waits, atomic schema migration and validation. A separate connection cannot bypass a stalled writer.

## Required review and tests

Review the design before implementation. Resolve exact directory creation, replacement and retirement races, SQLite transactions, storage synchronization, schema migration and recovery authorization. Do not use the prior scratch candidate without a separate review.

Use synthetic files and offline tests for crashes at each state boundary, interrupted writes, cleanup and retirement failures, malformed records, stale recovery views, concurrent report changes and unexpected staging entries. Verify both the normal path and restart. Run an independent review of the combined code and matching tests.

## Boundaries

Do not change deployment, live services or real media. Do not delete unowned staging. This plan does not authorize a production migration.
