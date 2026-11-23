# Bulk approval recipient snapshot

## Goal

Prevent bulk initial approval from overwriting a selected review that changes during approval. Preserve the preview and all jobs on refusal.

## Scope

- Reproduce concurrent recipient body and source changes with a second synthetic database writer.
- Bind the recipient source and body observations to candidate construction and the writer transaction.
- Keep existing size bounds, hold diagnostics, preview handling and edition safeguards.
- Test unchanged records, changed source or bytes, deletion and rollback. Review independently.
- Group membership, date evidence, composer interleavings and preview replacement remain separate work.

## Status

The bulk recipient guard is integrated from `/tmp/music-flow-bulk-approval`. Focused combined tests, `go vet` and the corrected race check passed. A race check first found four stale peer expectations; the test now compares the peer bytes saved after the concurrent change. Independent review found an ordinary approval diagnostic ordering gap; a separate isolated fix is under investigation. Bulk group, date and composer interleavings remain open. Preview replacement has a separate plan.
