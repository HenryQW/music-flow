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

**Recording**:
A particular recorded performance or mix of one or more musical works. The same recording can appear on several releases.
_Avoid_: Song, when the particular recorded version matters

**Release**:
A specific edition of an album or single, with its own disc and track order. Editions can share a title and recordings without being the same release.
_Avoid_: Album, when an exact edition is required

**Release group**:
The collection of editions of an album or single. A release group does not identify one specific edition.
_Avoid_: Release, when referring to the collection of editions

**Release track**:
A numbered position for a recording on a release. The same recording can occupy different positions on different releases.
_Avoid_: Recording, when referring to the position on a release

**Published copy**:
A stored music file made available to the listening library after processing and validation. It is not a temporary conversion made for one playback session.
_Avoid_: Cached copy, stream

**Metadata provider**:
An external catalogue used to obtain recording details, release details, artwork or lyrics.
_Avoid_: Tagging library

**Import batch**:
A set of source files handled together by an import operation. It can contain only part of a release.
_Avoid_: Complete album

**Output profile**:
The chosen encoding format and quality settings for newly encoded listening copies. Existing compatible lossy audio can retain its original encoding.
_Avoid_: Output format, when quality settings are also intended

**Candidate**:
A provider's recording and release offered for review. It proposes values; it is not verified identity.
_Avoid_: Match, which implies that identity is established

**Manual correction**:
A metadata field value entered by the user rather than accepted from a provider.
_Avoid_: Automatic enrichment

**Review hold**:
A track awaiting a human decision about its identity or metadata rather than a technical retry.
_Avoid_: Failed track

**Source priority**:
The order used to select descriptive values from eligible providers after identity checks.
_Avoid_: Match confidence, which concerns whether a candidate is eligible

**Metadata snapshot**:
Stored approved field values and their sources for an accepted release or release track.
_Avoid_: Provider cache, which can expire independently

**Rebuild**:
Regenerating published files with approved metadata and the selected output profile.
_Avoid_: Metadata refresh

**Metadata refresh**:
An explicit request to preview new provider values and apply them only after user approval, while preserving manual corrections and accepted identity.
_Avoid_: Rebuild, which does not itself request new metadata

**Storefront**:
A provider's country-specific catalogue, not a statement of a song's or text field's language.
_Avoid_: Song language
