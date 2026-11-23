# Approval group snapshot

## Goal

Prevent ordinary approval from saving a recipient after the release or destination-folder members used by its review change. Keep current safety checks and leave all affected data unchanged on refusal.

## Scope

- Reuse the fixed-size job digests and writer-locked membership checks already used by release corrections and links.
- Bind each decoded group member to the bytes read for that member. Bind later date-evidence reads to the same digests.
- For a different identity, check both the earlier release and the unassociated destination folder used for date validation.
- Refuse added, removed or edited relevant members under the writer lock. Permit unrelated valid changes.
- Preserve preview, job, history and output evidence on refusal. Keep existing admission limits and do not add a raw-body copy per group member.
- Use synthetic interleavings and independent review before integration. Keep bulk approval and separate composer records explicitly open until their reads are bound too.

## Status

The ordinary recipient guard and group fix are integrated. Synthetic tests cover member entry, departure and edits, date evidence, different identities, rollback and malformed membership diagnostics. Focused web tests, the selected Go race check and `go vet -p=1 ./...` passed before the compatibility fix. The prior six-group flow run exposed unrelated-record blocking, lost error types and masked decode errors. Focused fixes passed, including the stale snapshot expectation found by independent review. A fresh offline run listed 1,401 top-level tests and all six groups exited successfully; individual skips were not recorded. A subsequent diagnostic fix preserves bounded concurrent hold and journal errors, and an unchanged binary source; it passed independent review, integrated focused tests in `/tmp/music-flow-diagnostic-integrated-20261123.log`, and race checks in `/tmp/music-flow-diagnostic-race-20261123.log`. A changed body larger than the permitted diagnostic read gets the stale-review error, without a journal diagnosis. Bulk approval and other composer interleavings remain open.
