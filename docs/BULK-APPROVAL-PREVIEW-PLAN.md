# Bulk approval preview snapshot

## Goal

Reject bulk approval when its saved preview changes after it is read. Preserve jobs, history and the current preview on refusal.

## Plan

- Reproduce edits, replacement and newer preview insertion with a separate synthetic SQLite writer.
- Bind the latest preview number and admitted body to a bounded recheck under the writer lock.
- Keep existing validation and diagnostic order. Test unchanged preview and rollback.
- Review independently and validate the integrated result.

## Status

Synthetic separate-writer tests reproduced stale approval after same-ID edits, preview deletion and replacement, and insertion of a newer preview. The fix is integrated and rechecks the latest ID and a bounded body digest under the writer lock. Independent review found no implementation defect. Integrated focused tests and `go vet -p=1 ./...` passed in `/tmp/music-flow-preview-integrated-20261123.log`. The final large-preview test passed in `/tmp/music-flow-preview-final-integrated-20261123.log`. Tests cover valid same-length edits, preview-size limits, a large writer read and rollback after deletion; mutation checks detected deliberately weakened guards. A change restored to identical bytes between checks remains outside this approach.
