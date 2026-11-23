# Independent publication during a delayed retry

## Goal

Let a ready job publish while an unrelated job waits for a stale-handle retry. Keep both jobs' publication evidence and recovery safe. The known gap is in [the proposal](PROPOSAL.md#automatic-retry-scope-and-known-gap).

## Verified starting point

`reserveJob` gives a valid delayed journal exclusive queue priority. `checkOtherPublications` blocks publication while another journal exists. The current synthetic test expects that deferral.

## Design questions

A second publication can leave a second journal after interruption. The current single-journal guard cannot accept that state without new recovery rules. A candidate design must prove these properties before implementation:

- Each saved journal has a valid identity, source approval, owned set and confined staging directory. Changed, malformed, held or unsupported evidence fails closed.
- Old and new output paths, staging paths and their parents cannot overlap or alias. Recheck filesystem and ownership evidence at the final publication boundary.
- A SQLite writer transaction binds the checked records to the proposed journal. Decide whether the saved journals alone prove their relationship or whether a durable pair record is necessary.
- Restart validates both journals and resumes or holds them without deleting evidence. Specify every interrupted save and completion state.
- The retry owner wins when its deadline arrives. A blocked candidate waits for a meaningful state change without repeated encoding or staging.
- An active attempt remains bound to its exact saved body. Unrelated workers and external filesystem changes cannot invalidate a publication decision unnoticed.

## Next steps

Inspect the existing staging and journal formats for a minimal proof. Independently review the design before changing the blanket guard. Start with synthetic tests for disjoint progress, overlap, changed ownership, interruption with two journals, due priority and bounded waiting. Keep production data and live services out of these tests.

[SQLite atomic commit](https://www.sqlite.org/atomiccommit.html) describes the database durability boundary. It does not make filesystem publication and database updates one atomic operation.
