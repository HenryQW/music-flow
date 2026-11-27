# Decisions: unattended implementation run, 2026-11-28

The owner asked to implement every open audit item, with scope "Everything listed" and permission to open pull requests and merge them on a guarded ready verdict. The owner was not available for the decisions below. An independent reviewer (Claude Opus 5.5, fresh context, given no recommendation) gave an opinion on each one.

| Decision | Options | Recommendation | Independent opinion | Call | Cost if wrong |
| --- | --- | --- | --- | --- | --- |
| Publication writer lock | A: keep the lock across renames and fsync. B: stage outside the transaction and lock only for the final renames. | A | A. Staging and validation already run before the lock (`internal/flow/store.go:3388-3399`). The lock covers only guards, renames, the re-hash of new files and the job save (`internal/flow/files.go:413-441`). Measure the hold time on the NAS before any change. | A, unchanged | Long publications stall Review. The result is slow but correct. |
| Automatic intake | A: active mode now. B: next dry-run slice only. C: documentation only. | B | B. The plan requires a private-copy approval construction run and an administrator dry-run review before active mode (`docs/AUTOMATIC-INTAKE-PLAN.md`, section 5). Live AcoustID gates remain open (`docs/MILESTONES.md`). | B. Active mode stays refused. | Active mode arrives later. |
| Items that need outside access | A: code against fakes, enabled. B: code behind disabled flags. C: record as blocked. | C | C. `docs/MILESTONES.md` forbids dummy adapters and inert controls. LRCLIB and QQ Music content-use and access are not established (`docs/PROVIDER-ENTRY.md`). | C | Calendar delay only. |

Items recorded as blocked (owner action required): QQ Music access permission, Cover Art Archive artwork and LRCLIB lyric content-use, live Lidarr notification intake and completed-import reconciliation, live AcoustID registration and terms, Plex and Plexamp migration, real-media and production acceptance, and image publication.
