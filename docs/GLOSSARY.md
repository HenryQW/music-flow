# Music processing

Language for identifying imported music and producing permanent listening copies.

## Language

**Source file**:
An imported audio file used to produce a listening copy. It can contain lossless or lossy audio.
_Avoid_: Master, which can imply lossless audio

**Work**:
A musical composition, distinct from any particular performance or recording of it.
_Avoid_: Recording

**Movement**:
A named or numbered part of a larger musical work. A movement can have its own work identity.
_Avoid_: Release track, when referring to the composition rather than its recorded position

**Composer**:
The person or group credited with creating a musical work.
_Avoid_: Performer, when referring to authorship

**Accepted composer authority**:
An immutable review of the complete composer credits for one exact edition, with distinct identities, exact names and explicit shared order. It is not approval of any source audio.
_Avoid_: Job approval, provider result

**Principal credit**:
An explicitly reviewed performer or ensemble credited as principal for one recording on an exact edition. Its identity, credited name and order are separate decisions, not conclusions from composer or conductor credits.
_Avoid_: Composer, when referring to performance

**Classical mapping**:
The reviewed use of edition composers as album artists, principal performers and ensembles as track artists, and position composers as composers. It keeps these roles distinct and does not establish completed import or permission to process audio.
_Avoid_: Automatic enrichment

**Recording**:
A particular recorded performance or mix of one or more musical works. The same recording can appear on several releases.
_Avoid_: Song, when the particular recorded version matters

**Release**:
A specific edition of an album or single, with its own disc and track order. Editions can share a title and recordings without being the same release.
_Avoid_: Album, when an exact edition is required

**Recording identity draft**:
An unapproved proposal that one source contains a particular recording at one exact edition position, with independent recording and edition-inventory evidence.
_Avoid_: Accepted identity, processing approval

**Release group**:
The collection of editions of an album or single. A release group does not identify one specific edition.
_Avoid_: Release, when referring to the collection of editions

**Release membership**:
The administrator's explicit decision, with written evidence, that a track belongs to one exact release. It adds release-wide checks to later approvals and identifier decisions and changes no metadata, queue or file. Its release number is never reused, and removing a track changes only its membership. A folder, filename, fingerprint, release group or iTunes release never establishes it.
_Avoid_: Album folder, which only suggests a release

**Release-wide correction**:
An explicit change of the album and album artists of every approved member of an associated release, previewed first and approved with written original-credit evidence. The values become manual corrections; published copies are replaced through normal validated publication.
_Avoid_: Metadata refresh, which asks a provider

**Release-value reuse**:
An explicit, unapproved choice to use current accepted album or album-artist values from another member of the same associated release for a member's first approval. It is not a release-wide correction or a new identity decision.
_Avoid_: Automatic inheritance, which implies no separate consent

**Release track**:
A numbered position for a recording on a release. The same recording can occupy different positions on different releases.
_Avoid_: Recording, when referring to the position on a release

**Published copy**:
A stored music file made available to the listening library after processing and validation. It is not a temporary conversion made for one playback session.
_Avoid_: Cached copy, stream

**Metadata provider**:
An external catalogue used to obtain recording details, release details, artwork or lyrics.
_Avoid_: Tagging library

**Metadata job**:
One on-request operation that asks a metadata provider, from its source copy and requests to the save or discard of its result. At most two run at a time. Scans and lyric-file inspection are not metadata jobs.
_Avoid_: Provider request, which is one network call within a job

**Import batch**:
A set of source files handled together by an import operation. It can contain only part of a release.
_Avoid_: Complete album

**Complete first-approval review**:
An unapproved, saved review of one exact source version, with every decision needed for its first processing approval. It is not evidence that other tracks have been reviewed or that discovery is complete.
_Avoid_: Approved track

**Reviewed initial-library selection**:
An exact saved set of complete first-approval reviews presented for one separate processing consent. Unresolved, skipped and future tracks are not part of that consent.
_Avoid_: Automatic import approval, complete library

**Output profile**:
The chosen encoding format and quality settings for newly encoded listening copies. Existing compatible lossy audio can retain its original encoding.
_Avoid_: Output format, when quality settings are also intended

**Candidate**:
A provider's recording and release offered for review. It proposes values; it is not verified identity.
_Avoid_: Match, which implies that identity is established

**Identifier check**:
A comparison of the catalogue identifiers in the imported tags with the provider's current record, shown as agreements and conflicts for review. It proposes no values.
_Avoid_: Verification, which implies that identity is established

**Identifier verification**:
The administrator's explicit decision, with written evidence, that one imported identifier tag belongs to the accepted identity. Only verified identifiers are written to listening copies. Approval, a candidate, an identifier check or fingerprint evidence never verifies an identifier.
_Avoid_: Identifier check, which only compares

**Fingerprint evidence**:
The recording identifiers that a fingerprint service links to audio similar to the source, shown for review. Similar audio does not establish the recording, edition, release track or position, and it proposes no values.
_Avoid_: Fingerprint match, which implies that identity is established

**Manual correction**:
A metadata field value entered by the user rather than accepted from a provider.
_Avoid_: Automatic enrichment

**Review hold**:
A track awaiting a human decision about its identity or metadata rather than a technical retry.
_Avoid_: Failed track

**Artist applicability consent**:
A separate confirmation that independent evidence establishes the non-classical track-artist rule for this recording and exact edition.
Every displayed name must be an applicable performing artist, not merely a composer.
It grants no accepted release classification or performer-role authority.
_Avoid_: Classification acceptance, role verification

**Artist resolution**:
A saved first-approval proposal that applies the displayed global source order to independently reviewed track-artist choices.
It retains exact ordered values, source outcomes and full MusicBrainz credit evidence, not role or processing authority.
_Avoid_: Artist identity, performer mapping

**Source priority**:
The order used to select descriptive values from eligible providers after identity checks.
_Avoid_: Match confidence, which concerns whether a candidate is eligible

**Different identity**:
A changed source at an approved path that the administrator recorded as another recording or edition. Its metadata starts from the new source; only selected manual corrections carry forward, and its own approval replaces the published copy.
_Avoid_: Upgrade, which implies the same recording and edition

**Retained external change**:
An owned published file that was edited or deleted outside this service, and that the administrator explicitly chose to keep as found. A later rebuild can replace it but does not delete its bytes.
_Avoid_: Repair, which implies the service restored the file

**Replaced track**:
A processed track whose published copy, approved metadata and output ownership the administrator moved to a newer source file at another path, after confirming the same recording and exact edition. It is not processed while that link remains. A mistaken link can be cancelled only before any later decision, when the exact earlier state can be restored without changing files.
_Avoid_: Upgrade, which implies automatic detection or better audio

**Metadata snapshot**:
Stored approved field values and their sources for an accepted release or release track.
_Avoid_: Provider cache, which can expire independently

**Rebuild**:
Regenerating published files with approved metadata and the selected output profile.
_Avoid_: Metadata refresh

**Metadata refresh**:
An explicit request to preview new provider values and apply them only after user approval, while preserving manual corrections and accepted identity.
_Avoid_: Rebuild, which does not itself request new metadata

**Lyric refresh**:
An explicit preview of a same-stem lyric file beside the approved lyrics of a published track, applied only after a separate approval. It replaces only the lyrics and does not change identity.
_Avoid_: Metadata refresh, which asks a provider

**Storefront**:
A provider's country-specific catalogue, not a statement of a song's or text field's language.
_Avoid_: Song language

## Word on the page

The pages use a plain word where the exact term above does not help the reader. Documents, code and saved data keep the exact term.

| Term in documents and code | Word on the page |
| --- | --- |
| Track or job, as one entry of the library | Song |
| Jobs, the page | Songs |
| Releases, the page | Albums; one edition stays "Release" with its number |
| Input discovery | Scan |
| Input folder | Source folder |
| Processing, active | Working |
| Queued or active work | In work or queued |
| Track that automatic matching still checks | Searching |
| Review hold | Needs review |
| Safety hold, held | On hold |
| Matched recording awaiting processing approval, without an open point | Ready to approve |
| The same, but one of the six values is empty | Needs a value |
| Match warning | Match differs |
| Interrupted search | Search stopped |
| Primary metadata fields | The six values, under "What goes into the copy" |
| Selected candidate, before its review | Match that you chose |
| Lock and Exclude from matching, for a field | Lock a value, or keep it out of the search |
| Saved record that does not decode | Damaged record |
| Imported value | From the file |
| Manual edit | By hand |
| Complete first-approval review, saved | Saved for the batch selection |
| Output profile | Format of new copies; Format of the copy, for one song |
| Audio preparation, validation | Convert and check |
| Published copy | Song in the library |
| Pending publication journal | New publications wait, with the reason |
| Private staging | Private work files |
| Automatic intake, the policy | Automatic approval |
| Dry run | Test only |
| Active approval | On, in automatic approval |
| Automatic catalogue matching | Automatic matching |
| AcoustID fingerprint | Audio fingerprint |
| Metadata source priority | Which source wins |
| Integration, provider | Service, in Settings |

The panels of the services in Review still use some of the exact terms. The consent texts of automatic approval use the words on the page. The policy record saves the text that a person confirmed, so an earlier confirmation keeps its earlier words.
