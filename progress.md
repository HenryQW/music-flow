# Development continuation

- Music Flow remains a review-gated prototype. See [Proposal](docs/PROPOSAL.md), [Milestones](docs/MILESTONES.md) and [Delivery plan](docs/DELIVERY-PLAN.md).
- Preserve source media, raw records, journals and staging. Use synthetic media and private fixtures for checks.

## Current state

- SQLite initializes each connection with its durability settings. The main store and scan recovery each keep one connection. Release lookups use indexes. Startup interrupts pending album previews in bounded batches.
- Jobs shows 100 tracks per page. Track links open the page with the selected track. Internal full-list reads still cover all jobs.
- Discovery reuses a source digest when no inspection copy or owned-output check intervenes. File witnesses, copy checks and publication guards remain required.
- See [Operations](docs/OPERATIONS.md#sqlite-and-bounded-reads) for the limits and storage decisions.

- Synthetic tests cover release-wide iTunes album-artist refresh and direct musical work review for a changed source. See the [implementation record](docs/DELIVERY-PLAN.md#remaining-implementation-after-the-november-28-audit).

## Open gaps

- Live provider access, content rights, verified import completion, automatic matching, player behavior and production acceptance remain open. See [Milestones](docs/MILESTONES.md#not-delivered).
- A changed hold record keeps only its own job held. A pending journal keeps other approved publications queued, and Jobs shows the reason. Publication during another pending journal needs a decision. See [publication recovery](docs/OPERATIONS.md#publication-holds-and-recovery) and the [remaining implementation](docs/DELIVERY-PLAN.md#remaining-implementation-after-the-november-28-audit).
- Cleanup keeps a staged file that another process replaced. A process that writes into an open private copy is not detected. See the [intake safety gap](docs/DELIVERY-PLAN.md#active-intake-safety-gap).
- The Review list can retain large individual records. See the [Review limits](docs/BOUNDED-REVIEW-PLAN.md).
- Stop the service before host database inspection. Preserve the database, `-wal` and `-shm` together. See [Operations](docs/OPERATIONS.md).
- Jobs can release eligible digest-bound capacity holds after consent and current safety checks. Some mixed records still block startup or unrelated work. See [Capacity hold resolution](docs/CAPACITY-HOLD-RESOLUTION.md).
