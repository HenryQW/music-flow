# MP3 verified release-track identifier plan

## Goal

Permit publication and journal recovery when a verified `MUSICBRAINZ RELEASE TRACK ID` source tag is read back from MP3 as `MUSICBRAINZ_RELEASETRACKID`. Keep exact values and verification decisions authoritative.

## Evidence

The pinned TagLib probe at `/tmp/music-flow-mp3-identifier-probe.vKVWRABk/output.log` and `frames.log` reproduced this mapping with synthetic audio. TagLib merges the spaced and underscore spellings into one read-back property and stores separate MP3 frames. Conflicting values remain together; sequential writes are order-dependent. Do not infer equivalence for other keys or formats from this probe.

## Constraints and validation

- Trace the approval, output-tag validation, unverified-identifier and journal recovery paths. Preserve exact source tags, decisions, bytes, values and unrelated fields.
- Admit only the demonstrated MP3 spelling when the original exact tag and values were verified. Refuse collisions among values selected for output; keep existing behavior when unverified aliases are omitted. Preserve the existing underscore-key approval behavior. Never authorize another identity from the spelling alone.
- Reproduce the failed publication before the fix. Use synthetic FLAC and MP3 sources and temporary output. Check successful publication, unchanged sources, explicit verification, read-back values, restart and recovery, conflicting aliases, duplicate values and missing verification. Preserve old files and journal bytes on refusal.
- Independently review the combined logic and run focused offline nonroot tests with pinned tools. Do not use providers, real media, credentials or deployment.
