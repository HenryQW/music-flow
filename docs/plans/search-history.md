# search history

Persist complete bounded per-attempt candidate lists for automatic searches, including criteria, ordering, provider, storefront and revision. Expose past lists on Review without another search and quick safe candidate reuse/selection. Legacy attempts remain honest and existing manual edits preserved. Start auto_match_search.go, auto_match_queue.go, auto_candidate.go. Prove with provider offline and distinct results across attempts plus legacy/revision.

- [x] Trace the normal entry points and existing stored data using PROPOSAL.md and OPERATIONS.md.
- [x] Exercise a missing behavior with synthetic input and implement the smallest complete flow.
- [x] Check the reachable action, refusal paths, retained evidence and output after restart where applicable.
- [x] Review the exact change independently and verify the integrated Linux suite.

Results and remaining limits are in the [integrated report](../REVIEW-WORKFLOWS-REPORT.md).
