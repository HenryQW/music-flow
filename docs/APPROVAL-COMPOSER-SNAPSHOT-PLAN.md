# Approval composer snapshot

## Goal

Prevent ordinary approval from saving a decision based on composer authority that changed during the request. Preserve the existing hold, validation and save error checks.

## Evidence and design

Ordinary approval has four conditional calls that can read composer authority for artist checks. Classical mapping can make a fifth read. The reads can observe different records, and the final transaction does not bind every observation. A synthetic writer interleaving tested an accepted mapping: the existing save guard refused a removed authority and a changed composer credit, while an unchanged authority queued successfully. The refused cases preserved the job and History. See `/tmp/music-flow-approval-composer/.approval-composer-test.log`. Other conditional paths and interleavings remain unverified.

A candidate guard can retain the presence and bytes of the first record, then compare each later read with it. Under the writer lock, it can check the observed record again before commit. The composer reader already limits a stored record to 1 MiB. A mismatch must roll back the job and History.

Prove this design with synthetic insertion, deletion, changed bytes and change-and-restore interleavings. Test an unchanged record, an unrelated record, an active hold and rollback. Confirm that existing safety errors still take precedence. Independently review before integration.

## Scope

This concerns ordinary approval only. Group membership, bulk approval and historical correction notes have separate work. Changes that occur and reverse between every observation cannot be detected by a snapshot check.
