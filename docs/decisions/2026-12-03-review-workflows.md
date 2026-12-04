# Review, source association and ownership decisions

The six implementation plans use the merged proposal at `c3ba13d`. Independent Opus review assessed these choices against its approval and publication rules.

| Goal | Options considered | Recommendation and independent opinion | Decision | Cost if too restrictive |
| --- | --- | --- | --- | --- |
| Adopt an existing output safely | Match staged bytes, accept equivalent media, or accept arbitrary files | Both reviews favored exact staged bytes for each adopted file | Require explicit adoption of a validated match after checking current ownership and pending publication | Equivalent but differently encoded copies need manual resolution |
| Associate renamed sources | Exact content, independently verified recording and edition, or names and duration | Both reviews favored exact identity and a unique missing source | A unique exact content match can establish a rename. Changed bytes require independently verified recording, release and release-track identity. Keep publication approval separate. | More replacements can require individual review |
| Retain provider content | Blanket provider permission, item-specific evidence, or exclusively local content | Both reviews favored item-specific use evidence | Record the selected item and approved uses. Bind approved bytes to their digest for embedding, sidecars and rebuild. Use synthetic fixtures for development. | Operators must document rights for each selected item |
| Rank changing fields | Replace all fields from one provider, or rank independently eligible fields | Both reviews favored field-level selection and explicit refresh | Protect manual decisions and rank timed lyrics ahead of plain candidates. Keep approval and file replacement separate. | Some optional fields remain empty when providers have insufficient evidence |
| Reuse previous searches | Replay queries or store bounded ordered candidate lists | Both reviews favored per-attempt lists | Store ordered results for new attempts. Recheck current evidence before selection. | Existing histories cannot recover missing candidates |
| Classify classical recordings | Infer from title or use catalogue evidence | Both reviews favored explicit structured evidence | Follow typed work relations and explicit movement order. Hold ambiguous or cyclic evidence for review. | Some classical recordings will need manual classification |

## Provider interfaces and evidence

| Provider | Interface evidence | Implementation consequence |
| --- | --- | --- |
| QQ Music | Tencent documents account-linked song search. The pinned community lyric client requests encrypted QRC lyrics. [Tencent interface](https://raw.githubusercontent.com/tencentmusic/qqmusic-skills/2ddf885da49ed820ba171ebea607588e63249ae1/qqmusic/SKILL.md), [user terms](https://y.qq.com/i/user_terms.html) | Keep the selected song identifier. Require separate original-credit evidence for metadata and item-specific permission for supplied lyric text. |
| LRCLIB | The catalogue exposes selected-record lookup by numeric identifier. [Interface](https://lrclib.net/docs.txt), [terms](https://lrclib.net/developers/terms) | Bind the record, permitted use and selected lyric content to the reviewed recording. |
| Cover Art Archive | A release listing names images for one edition. Image requests may redirect to archive storage. [Interface](https://musicbrainz.org/doc/Cover_Art_Archive/API) | Use an exact release and listed image. Check the destination, media content and rights before retaining approved bytes. |
| MusicBrainz | Work relationships identify part and parent works. A series order describes a different relationship. [Work](https://musicbrainz.org/doc/Work), [interface examples](https://musicbrainz.org/doc/MusicBrainz_API/Examples) | Follow typed work links. Require evidence of movement position before writing a number. |
