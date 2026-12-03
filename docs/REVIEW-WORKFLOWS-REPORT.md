# Music Flow review workflows, 3 December 2026

## Delivered scope

The local branch `feat/complete-review-workflows` contains the six changes below in `22c5e1f062c052421550552fe607db67478a5e46`. Its base is `c3ba13dd61ee8947fcc75ff4f233d31627a4003a`.

| Area | What an operator can do | Boundary |
| --- | --- | --- |
| Provider content | Choose a QQ Music title or artist, supply licensed lyrics, retrieve a selected LRCLIB lyric, or embed a selected Cover Art Archive image. | QQ Music lyric text comes from the operator. Image retention and embedding require separate permissions for the exact edition and image. |
| Field priority and refresh | Rank eligible reviewed values per field. Preview a published artwork or lyric change and approve its replacement. | Timed lyrics take precedence over plain lyrics. Source order resolves equal formats. Locks and manual corrections still apply. Published genre, date and credit refresh have field-specific limits. [Field coverage](PROPOSAL.md#source-priority) |
| Search history | Open the ordered candidates from a saved iTunes or MusicBrainz attempt without another search. | Each list has a 128 KiB limit. Review shows omissions. Older histories contain only the information recorded at the time. |
| Renamed sources | Associate a uniquely matched missing source during discovery and retain its corrections and output. | Changed bytes require independently established recording, edition and release-track identity. Incomplete scans or ambiguous matches require review. [Discovery limits](SOURCE-UPGRADES.md) |
| Classical metadata | Review a classical classification proposal and use a validated parent-work chain and movement number. | Both catalogues must support classification. Movement order comes from the immediate parent. The hierarchy reader accepts at most eight works. |
| Output ownership | Adopt a matching collision, release ownership while retaining the files, or unlink a source after publication. | Adoption compares each file with validated staged bytes. Unlink preserves the current publication. It does not restore an earlier output. |

## Decisions

The decision record covers [content rights, field priority, search history, source identity, classical evidence and output ownership](decisions/2026-12-03-review-workflows.md). Direct QQ Music lyric retrieval still needs an authorized interface with a verified lyric representation. [Interface assessment](QQ-MUSIC-PLAN.md#selected-lyric-interface-assessment)

## Verification

| Check | Result |
| --- | --- |
| Linux suite in an offline, nonroot container | `bash .github/ci/test-group.sh flow N 16` passed for all 16 values of `N`. Both web groups passed. |
| Final browser form change | Both web groups passed again in 126.500 and 219.206 seconds. `bash .github/ci/test-group.sh other 1 1` passed formatting, static analysis, shard checks and remaining package tests. `node --check internal/web/static/app.js` passed. |
| Saved search | A browser opened a stored MusicBrainz list and selected the expected synthetic recording. The service received no provider request. |
| QQ Music selection | The ordinary form measured 196,604 encoded bytes with large artist edits. It excluded the 65,535-byte lyric. The separate selection form included both edits and lyrics. A real form submission saved candidate 42 and retained the edited title. |
| Independent review | Corrections covered concurrent rights changes, edition conflicts, output changes during rename, nested movement numbering and form size. The reviewer accepted the final form diff at tree `30e244e4cd306c001543be86b33448c221decfdc`. |

The full flow and web suite ran on tree `2f29fd1e33ab50c0018bec11150e91879ba66ece`. The final code change touched two templates and browser JavaScript. Both web groups and the remaining checks ran against that change. The local commit contains the tested application files. The commit helper exceeded its inspection output limit on the implementation diff. Native Git committed the checked index after verifying the branch, base and staged tree.

Live provider access and content rights, Lidarr completion evidence, AcoustID matching coverage, Plex history and iPhone Plexamp playback still need separate acceptance. Production-image and real-library acceptance were outside this run.

## Operator handoff

Local review can start at the implementation commit. Production acceptance requires separately authorized sources, provider access and item-specific rights. Publication and deployment require separate authorization.

## Helper and next steps

No privileged helper was installed. The browser sessions closed and the task-owned synthetic services stopped. The next useful measurement is rename discovery on a representative read-only library. Record collection size, full-pass completion and scan time before changing the 1,000-job automatic-association limit.
