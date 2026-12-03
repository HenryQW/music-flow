# output ownership

Implement normal UI actions to adopt eligible existing output after a path collision, release ownership while retaining all files, and unlink a source after approval. Preserve external bytes, sidecars, concurrent-publish and journal integrity, accurate approvals and ownership/provenance. Use existing snapshot checks, explicit confirmation and atomic state transitions. Test external file, collisions, stale requests, restart and subsequent scan/rebuild behavior.

- [x] Trace the normal entry points and existing stored data using PROPOSAL.md and OPERATIONS.md.
- [x] Exercise a missing behavior with synthetic input and implement the smallest complete flow.
- [x] Check the reachable action, refusal paths, retained evidence and output after restart where applicable.
- [x] Review the exact change independently and verify the integrated Linux suite.

Results and remaining limits are in the [integrated report](../REVIEW-WORKFLOWS-REPORT.md).
