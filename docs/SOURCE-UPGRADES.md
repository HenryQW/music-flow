# Automatic source rename linking

Discovery can associate a newly named source with a missing, previously published source. The receiving track keeps the earlier corrections, approval history and managed output. It stays in Review until an administrator approves publication for the new source.

| Source evidence | Discovery action |
| --- | --- |
| One incoming source has the same bytes as one missing published source | Link after checking both records and the managed output. |
| The bytes differ and both sources have independently reviewed identities | Link only when the MusicBrainz recording, release and release-track identifiers all agree. |
| Duplicate source, hardlink, ambiguous identity, changed output or incomplete scan | Leave the track available for individual review. |

Each discovery pass examines at most 500 supported files or 2,000 new directory entries. Automatic association requires one complete pass. The database check permits at most 1,000 jobs and also limits the size of stored records. The final transaction verifies the candidate records, source paths and filesystem observations before transferring ownership.

A recording fingerprint can support recording identification. A release-track identifier distinguishes an entry on a particular edition. An earlier match based only on a fingerprint or tags cannot qualify a changed file for automatic association. [MusicBrainz identifiers](https://musicbrainz.org/doc/MusicBrainz_Identifier)

After publication, unlinking keeps the current approval and output. The earlier source becomes skipped. An absent earlier file requires the path and hash evidence saved by automatic association. Older links require the earlier file. The transaction rechecks the current source, the earlier directory and managed files.

See [input discovery](OPERATIONS.md#input-discovery) for operation and recovery.
