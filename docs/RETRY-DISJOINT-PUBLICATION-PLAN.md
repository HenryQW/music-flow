# Independent publication during a delayed retry

## Goal

Let a ready job publish while an unrelated job waits for a stale-handle retry. Keep both jobs' publication evidence and recovery safe. The known gap is in [the proposal](PROPOSAL.md#automatic-retry-scope-and-known-gap).

## Verified starting point

`reserveJob` gives a valid delayed journal exclusive queue priority. `checkOtherPublications` blocks publication while another journal exists. A synthetic regression confirms that a disjoint ready job stays queued before the retry deadline; the existing guard remains in place. Independent design review found that saved journals lack inode or mount witnesses and that the current contract does not exclude every external writer or mount change. Those observations require a filesystem proof before the guard can change.

## Design questions

A second publication can leave a second journal after interruption. The current single-journal guard cannot accept that state without new recovery rules. A candidate design must prove these properties before implementation:

- Each saved journal has a valid identity, source approval, owned set and confined staging directory. Changed, malformed, held or unsupported evidence fails closed.
- Old and new output paths, staging paths and their parents cannot overlap or alias. Recheck filesystem and ownership evidence at the final publication boundary.
- A SQLite writer transaction binds the checked records to the proposed journal. Decide whether the saved journals alone prove their relationship or whether a durable pair record is necessary.
- Restart validates both journals and resumes or holds them without deleting evidence. Specify every interrupted save and completion state.
- The retry owner wins when its deadline arrives. A blocked candidate waits for a meaningful state change without repeated encoding or staging.
- An active attempt remains bound to its exact saved body. Unrelated workers and external filesystem changes cannot invalidate a publication decision unnoticed.

## Next steps

An isolated restart test holds an unexpected pair of journals in six path, ownership and source cases. A synthetic worker test reproduced a redirected exchange when an output parent became a symbolic link after the hash check. The earlier fix opened both parents without following links.

A later regression test replaced a checked parent with another ordinary directory. Before the fix, publication moved unrelated bytes during replacement, retirement and first publication from staging. Publication now hashes each entry relative to its open parent and uses the same directory for rename and sync. It checks that the configured path still names that parent around the move. The synthetic test also covers symbolic-link replacement.

A directory can still move after the final check and before the kernel call. The held descriptor prevents a rename into a different directory, but the operation can affect the original directory after it moves. The parent identity check does not prove mount identity. Leaf names can also change after a hash check. Keep the exclusive retry guard until a design proves disjoint paths and safe restart recovery.

[SQLite atomic commit](https://www.sqlite.org/atomiccommit.html) describes the database durability boundary. It does not make filesystem publication and database updates one atomic operation.
