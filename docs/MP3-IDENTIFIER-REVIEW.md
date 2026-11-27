# MP3 release-track identifier review

## Scope and decisions

- Match only `MUSICBRAINZ RELEASE TRACK ID` to the observed MP3 read-back key `MUSICBRAINZ_RELEASETRACKID`.
- Preserve the original metadata and approval. Add the mapped verification to a temporary copy for read-back checks only.
- For the spaced key, require one exact verified value with evidence. Hold ambiguous selected keys and values.
- An unverified source identifier is omitted under the existing publication policy. A staged unverified identifier holds recovery.
- Check staged metadata before any further journal recovery operation, including after an exchange.
- Preserve the existing canonical-only behavior for exact verified duplicate values and explicitly resolved differing values. Hold simultaneous aliases selected for output, including two unsupported spellings.
- Do not hold raw aliases that `Published` omits. The renderer clears existing tags, writes only selected tags, then checks the read-back. The saved raw tags, exact decisions, warnings and history stay intact. Staged audio with unverified identifiers still holds recovery.
- Keep ambiguous staged identifiers reviewable. Save valid decisions while holding the journal. Permit archive only when existing file and exchange checks allow it.
- Hold a journal if its staged MP3 lacks an approved release-track value, including after an interrupted exchange. Check each selected normalized spelling. Map only the demonstrated spaced spelling; require the exact key for other spellings. This omission also occurs on the baseline.
- Preserve the original JSON bytes of an unchanged live journal across decision saves, retries and held-state saves. Refuse unsupported raw journals before saving identifier decisions.

## Changed files

| File | Purpose |
| --- | --- |
| `internal/flow/identifiers.go` | Exact MP3 read-back verification and reviewable recovery holds. |
| `internal/flow/media.go` | Validate the demonstrated output spelling after rendering. |
| `internal/flow/store.go` and `internal/flow/pending_raw_guard.go` | Preserve unchanged journal bytes and report retry holds. |
| `internal/flow/mp3_release_track_test.go`, `internal/flow/mp3_identifier_review_test.go`, `internal/flow/mp3_alias_omission_test.go` and `internal/flow/mp3_other_release_track_recovery_test.go` | Synthetic publication, compatibility, refusal and recovery regressions. |
| `internal/web/templates/pages.html` and `internal/web/templates/recovery.html` | Explain identifier and journal review. |
| `docs/OPERATIONS.md` | Record recovery behavior. |
| `docs/MP3-IDENTIFIER-REVIEW.md` | Record decisions, evidence and limits. |

## Evidence

| Evidence | Result |
| --- | --- |
| `/tmp/music-flow-mp3-identifier-probe.vKVWRABk/output.log` | The spaced source key reads back as the underscore key. Alias collisions can merge values. |
| `/tmp/music-flow-mp3-identifier-probe.vKVWRABk/frames.log` | Frame inspection shows duplicate and mixed release-track values. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/repro.log` | Before the implementation, synthetic publication failed with `tag validation failed for MUSICBRAINZ RELEASE TRACK ID`. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/compat-baseline.log` | Exit 0. Both canonical-only multiple-value publication cases passed on the reconstructed baseline. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/compat-before.log` | Exit 1. The same cases reproduced the candidate regression: both were held before rendering. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/compat-final.log` | Exit 0. Publication, source hashes, alias refusals, restart and journal recovery passed after the correction. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/compat-identifiers.log` | Exit 0. Identifier and staged-journal regression selection passed after the correction. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/profile-state.log` | Exit 0 before the compatibility correction. Held and replaced profile state selection passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/profile-provider.log` | Exit 0 before the compatibility correction. Provider and queued profile selection passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/final-profile-recovery.log` | Exit 0 before the compatibility correction. Profile recovery and codec, sample-rate and channel refusal selection passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/profiles.log` and `profiles-test.log` | The combined profile selection timed out after 45 seconds. The three selections above subsequently passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/review-gaps-before.log` | Exit 1. Reproduced unsupported-alias publication, blocked decision and archive preview, and missing approved staged identifiers. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/review-baseline-missing.log` | Exit 1. The missing approved staged identifier also published on the reconstructed baseline, before and after exchange. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/review-journal-bytes-before.log` | Exit 1. Saving decisions changed whitespace in a valid journal value. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/final2-mp3.log` | Exit 0. Synthetic publication, all three review gaps, byte-preserving retry, refusals and canonical compatibility passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/final2-journal.log` | Exit 0. Journal archive, malformed, duplicate, unsupported and linked-evidence selections passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/final2-identifiers.log` | Exit 0. Identifier, staged-journal and saved rebuild selections passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/final2-web.log` | Exit 0. Recovery confirmation and identifier forms passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/final3-raw.log` | Exit 0. Additional malformed and duplicate journal startup cases passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/final3-profile-actual.log` | Exit 0. Profile recovery and codec, sample-rate and channel refusal selection passed before the alias omission correction. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/final3-profile.log` | Exit 0 but no tests matched. This probe provides no validation. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/alias-omission-baseline.log` | Exit 1. The unverified and mapped-only cases published; the spaced-only case failed read-back validation. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/alias-omission-before.log` | Exit 1. The candidate held all three cases before rendering. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/alias-omission-final.log` | Exit 0. All three cases and selected-alias and journal safety regressions passed. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/alias-final-identifiers.log` and `alias-final-journal.log` | Exit 0. Identifier and journal selections passed after the omission correction and before the final equivalent guard cleanup. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/other-key-before-extended.log` | Exit 1. Missing selected hyphenated identifiers published before and after exchange. An exact selected key with an omitted alias was held. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/other-key-final.log` | Exit 0. The new missing, differing, exact, omitted and mapped-key recovery cases passed with the publication and journal regressions. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/other-key-identifiers.log` | Exit 0. Identifier and staged-journal regression selection passed after the correction. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/other-key-journal.log` | Exit 0. Journal archive and malformed evidence selections passed after the correction. |
| `/tmp/music-flow-mp3-slice.DlF5Ailj/other-key-profile.log` | Exit 0. Profile and codec refusal selections passed after the correction. |

The baseline is a copy of the candidate checkout with its two changed production files restored from the original checkout. Its `identifiers.go` SHA-256 is `b06aae832104b6c7853e39131e68755030f81a97d8e30a73291ae8df3669f8a7`; its `media.go` SHA-256 is `eceff2fe515ac32318882ad9d4718a50c61d9980336470ee975fd255a88debe8`. The same new test ran against both versions before the correction.

The logs record the exact container commands and heartbeats. `run-check.sh`, `baseline-check.sh`, `compat-check.sh` and `web-check.sh` in that directory record the test harnesses. They use the local image `sha256:994de3b62ce7746d377393feeecd53a2f717cd24aa68fc16a2ce0736bdb1194c`, no network, a nonroot user, a read-only checkout and task marker, and an executable temporary filesystem.

## Limits

- The complete repository test suite was not run. Tests use synthetic audio only.
- An independent review at `e5f7757` checked selected, omitted and conflicting identifiers, including recovery before and after file exchange. All nine `TestMP3` tests passed offline on Linux with synthetic audio. The reviewer found no further defect in this correction.
- This slice does not establish equivalence for other key spellings or file formats. It does not infer identity evidence.
- The original worktree has diverged from the copied baseline, including `internal/flow/media.go` and `docs/OPERATIONS.md`. Review and reconcile those changes before any integration.
- The evidence logs are in temporary storage and are not part of this checkout.
