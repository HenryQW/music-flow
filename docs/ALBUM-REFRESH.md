# Provider album refresh

## iTunes album title

A user can request a fresh iTunes collection response for one explicitly associated release. The request needs separate consent. It does not approve identity, fields, import, or processing.

Every approved member must have a current-source accepted recording and an independently accepted iTunes digital edition. The accepted editions must identify the same store and collection. The native collection and MusicBrainz release layouts must have complete matching positions and known iTunes durations. The fresh response must retain every native field except the collection title, including fields the typed parser does not use. The response is limited to 128 KiB and saved separately from older evidence. Other response changes fail closed.

The source order must be complete and rank iTunes ahead of MusicBrainz. Other providers have no eligible edition-bound album evidence in these actions. If no settings row exists, the unchanged built-in defaults apply without saving a row. Supported historical settings use the same defaults for missing fields. Unsupported or changed saved settings block the request. Settings forms reject submissions based on stale displayed versions. This slice does not resolve a higher-priority eligible provider. A pending request survives restart as interrupted. A late response cannot replace a later request.

The user must provide written original-title evidence and written evidence that the release is not mixed-language. Each needs a separate confirmation. A separate application confirmation follows the preview. Manual ALBUM values and prior reviewed titles stay protected. The application preserves other metadata and queues only eligible approved members whose ALBUM changes.

The application checks saved evidence, settings, membership, source files, pending journals and owned output inside one database transaction. An external process can still change an output file after the final file check. Do not use this slice as evidence that the full proposal is complete or production-ready.

Focused offline tests used fake providers and generated audio. They covered one- and two-member application, consent, settings, preserved native evidence and transaction safety. See `/tmp/music-flow-settings-review.uE0OHklK/REPORT.md`. A separate synthetic browser check exercised stale settings forms, independent settings categories, keyboard reorder and the ordinary move form. It did not test pointer dragging, media or providers. See `/tmp/music-flow-browser-settings.Pd1zoSZX/REPORT.md`.

## iTunes album artist

On **Releases**, open **Refresh iTunes album artist** for the associated release. Request a fresh observation from its accepted storefront and collection. Every approved source needs an independently accepted digital edition. A release keeps at most 100 artist observations within 1 MiB. A request that could exceed either limit is refused before dispatch; earlier observations and decisions stay. Only the collection wrapper's `artistName` may differ from the accepted responses. The full wrapper credit becomes one `ALBUMARTIST` value.

Enter separate evidence for the original credit, the single-language release and the non-classical credit rule. Confirm each finding and preview the effect on every member. Application requires a separate confirmation of that exact preview. It protects manual and previously reviewed credits. A repeat iTunes refresh must match the prior application, job lifetime, source, edition and recording identity.

Application takes the SQLite writer lock before checking the observation, approval records, provider order, member sources and owned outputs. It saves the decision and queues changed published members in one transaction. The normal worker validates each replacement. An external writer can still change a file after the final check.

The service keeps up to 100 artist previews per release within a total of 1 MiB. When that history is full, it preserves previous reviews and refuses new previews. Saved requests remain accessible from Releases if membership cannot be read.

The refresh supports the original nine-column History table and jobs saved before the History completeness flag existed. It appends through the ordinary job writer without scanning or limiting earlier events. An unsupported History declaration or an unexpected trigger on the affected tables blocks the write.

## MusicBrainz album title

An associated release can request a fresh MusicBrainz album title. Each approved member must have separately accepted recording and edition evidence. The complete fresh release layout must match those decisions. The request uses the accepted release identifier and requires MusicBrainz to rank ahead of iTunes.

The request, the original-title review, the non-mixed-language review and the application need separate consent. The two reviews also need written evidence. A request or preview does not approve an identity, an import or processing.

Earlier forms asked whether the release was a "mixed album" without naming language. Review those saved notes before relying on an earlier decision. The application retains them unchanged.

The preview shows each member's current album, source and proposed effect. It protects manual corrections and earlier reviewed album choices. It binds the current source order, members, saved evidence, source files and owned output. A changed binding requires a new request or preview. The retained request includes the bounded native response.

Application saves the decision and eligible member updates in one database transaction. It marks the changed field as MusicBrainz. Published members enter the validated replacement queue; their existing output stays until replacement succeeds. Skipped and failed members keep their state. Unapproved members and members with an equal value do not change.

The application rechecks saved evidence, members, source and owned output inside the transaction. An earlier synthetic probe inserted a pending journal before the transaction and showed that the application overwrote it. The current regression refuses that change and preserves the journal. The probe used a second direct database connection that bypassed the application locks; it did not authorize that writer. An external file can still change after the final check. A synthetic probe held the job and preserved an edited file; it did not prove safety for all timings. Stop the service before you inspect its database. Preserve its database companions as described in [operations](OPERATIONS.md). See `/tmp/music-flow-album-gap.ymGOmrZH/artifacts/REPORT.md`.

The refresh rejects an invalid saved output profile before it can queue a member. It checks the original saved bytes for null, repeated, noncanonical or invalid profile values and checks the supported range. A historically absent profile retains its earlier zero-value behavior. The refresh does not repair the saved record.

Failed, absent and interrupted observations do not authorize a title change. Other providers and ordinary folder groups remain open. Production use and content rights require the separate checks in [provider entry](PROVIDER-ENTRY.md).

## iTunes album fallback

This separate action uses the accepted iTunes album title when MusicBrainz has none. It does not change the named MusicBrainz or iTunes refresh actions.

| Condition | Rule |
| --- | --- |
| Source order | The saved order is complete, ranks MusicBrainz ahead of iTunes, and equals the current settings. Providers without eligible album evidence do not block either position. |
| MusicBrainz basis | The latest MusicBrainz album request is `absent`: its native response has no release title, and its complete layout matches the accepted edition of every approved member. The request binds the same members, order and order version. Its age is not limited. A newer MusicBrainz request replaces it as the basis. |
| iTunes edition | Every approved member has the same current-source accepted iTunes digital edition. The edition is linked from the saved MusicBrainz purchase relationship and shares one store and collection. |
| iTunes response | A fresh native collection response may differ from the accepted response only in the collection title. The response is limited to 128 KiB. |
| Replaced values | Only `imported` ALBUM values change. Manual corrections, reviewed titles and earlier provider values stay protected. |

The request, the original-title review, the non-mixed-language review and the application need separate consent. Each consent is its own checkbox, and both reviews need written evidence. A missing consent or missing evidence is refused without a write. The request token binds the members, source order and MusicBrainz request. Each retained iTunes request names that MusicBrainz request and the SHA-256 hash of its canonical JSON encoding, which includes the native response. The hash identifies the parsed request, not the stored row text. A newer MusicBrainz request, a changed order or order version, or a changed member, source or output makes the request or preview stale.

Request and preview admission count and size the retained history in SQL under the database writer lock, in the transaction that inserts the row, as the iTunes album artist review does. Another writer cannot fill the history between the check and the insert, and a refusal changes nothing. A database failure shows a general message; the server log keeps the details.

The application takes the database writer lock first. It then compares all saved MusicBrainz, iTunes and fallback album evidence and rechecks the basis, settings, members, layout and protections. It saves the decision and member updates in that transaction. The decision retains the preview, which contains the MusicBrainz request reference and the native iTunes response. The field source becomes `iTunes`. Published members enter the validated replacement queue; their existing output stays until the replacement succeeds.

Limitations:

- An applied value is no longer `imported`. A later fallback, MusicBrainz refresh or iTunes refresh refuses it, because none of them has its own decision for that value. A later change needs a manual correction.
- The fallback does not query MusicBrainz. Request the MusicBrainz album title first on its own page.
- Failed, interrupted and observed MusicBrainz requests do not authorize the fallback. Other provider evidence is not supported.
- An external process can still change an output file after the final file check.

## Album-artist refresh

A separate review can use the retained MusicBrainz release observation for ALBUMARTIST. Each name in the ordered credit becomes one tag value. Join phrases remain review evidence. Written original-credit, non-mixed-language and non-classical evidence each need separate consent. Application needs another consent.

The preview checks the accepted edition, layout, member records, source order, source files and owned output. Manual corrections and earlier reviewed credits stay protected. A later provider refresh needs the prior applied decision and the same accepted identity. Older decisions without the identity hash remain readable but cannot authorize that repeat. Unapproved members do not change. Changed published members enter the validated replacement queue.

The application checks its database evidence and files again inside the transaction. An external writer can still change a file after the final check. The observation, preview and application do not approve identity or import.

## Cross-provider release refresh

The named album and album-artist actions require the selected provider to rank first among providers with eligible edition-bound album evidence. A lower-ranked value requires current evidence that the higher eligible provider lacks that field for the accepted edition.

| Higher provider | Evidence available for a missing field |
| --- | --- |
| iTunes | A valid collection response requires a title and artist. A failed request, incomplete layout or missing accepted edition leaves the field unresolved. |
| MusicBrainz | A matching release layout can record an absent title. This observation gives no evidence about an absent album artist. |

An empty search cannot establish absence on a specific edition. The available observations support one title fallback: MusicBrainz ranks ahead of iTunes, its exact release lacks a title, and iTunes has a title for the same edition. Neither provider supplies equivalent evidence for an album-artist fallback. Manual corrections keep priority.

## Local checks

A focused synthetic Linux test exercised the ordinary iTunes album refresh and MusicBrainz-to-iTunes album fallback with other providers ahead or between them. Both applied only the album title and retained the saved source order and provider provenance. The focused album, title, artist, genre and lyric regression selection passed. Provider failures still do not establish absence, and a general field-priority refresh remains open.

Synthetic offline Linux tests covered separate consent, native response and layout checks, source and output changes, manual protection, group membership, transactional application, generated-audio publication and restart. The combined candidate also passed relevant MusicBrainz date and imported genre checks. Scoped Go static analysis passed.

A separate generated-audio regression first reproduced unsafe profile values, then verified that the refresh refused them without changing saved evidence, source or output. It covered null, invalid range, duplicate and noncanonical fields, plus valid and historically absent controls. See `/var/folders/g9/1chy74390538p4nsnb7yc4xw0000gn/T/music-flow-profile-safety.foJ3hBBC/evidence/REPORT.md` and `/tmp/music-flow-album-profile-cross.log`.

A generated-audio test inserted a validated pending journal at the transaction boundary. The previous code overwrote it. The current code refused the update and preserved the saved row, staged files, source and output. See `/tmp/music-flow-album-regression.A0ooAKle/artifacts/REPORT.md`. Relevant album and date tests and scoped Go static analysis passed on the integrated source in `/tmp/music-flow-album-integrated.6uEN4J2m/check.log`.

A named browser rendered an authenticated synthetic handler response and showed separate unchecked consents. This check used saved HTML and did not submit a live form. See `/tmp/music-flow-album-validation.sGQ0WGyo/MAIN-BROWSER.md` and `REPORT.md` in the same directory.

A later local browser test submitted the separate request, review and application decisions with generated audio and a fake provider. Missing consents returned HTTP 400. The replacement kept the manual date, unrelated tags and source files; the unapproved member stayed unchanged. Evidence and output survived a graceful service restart. The 550-file source comparison used sequential reads. The provider and relay needed forced stops after task ownership checks. See `/tmp/music-flow-album-browser-verify.2zmR5gQE/REPORT.md`. This check predates the mixed-language wording correction. A focused authenticated handler test passed after that correction. A browser rendered its saved response and showed the new evidence label and unchecked consent. See `/tmp/music-flow-album-language-browser.lbGQzov7/evidence/snapshot.log`. This was not a live form submission.

Separate synthetic tests covered ordered album-artist credits, independent reviews, manual protection, repeated refresh and restart. A generated-audio transaction-boundary test first saved a stale decision after a source or output change. The integrated check refused both changes and preserved the edited bytes. Relevant album, album-artist, date and genre tests and scoped Go static analysis passed in `/tmp/music-flow-artist-integrated.r7qm9gk5/check.log`. A browser rendered a saved synthetic handler response with separate unchecked consents. It did not submit a live album-artist form. See `/tmp/music-flow-albumartist-language-browser.NJCHtibq/evidence/snapshot.log`.

A later local browser submitted the artist request, three reviews and application using a fake provider. Five separate requests without consent returned status `400`. The approved member received the ordered names; the unapproved member remained unchanged. Other tags and decoded audio stayed unchanged. Saved evidence and output survived two graceful restarts. The 565-file input comparison used sequential reads. The generated sources had `.flac` names but contained Advanced Audio Coding audio in the container used by `.m4a` files. This test did not check Free Lossless Audio Codec decoding or transcoding. The confirmation build reused the original build cache. One help command omitted the required browser session; it did not open a browser. All browser interactions used the named session and it closed. See `/tmp/music-flow-albumartist-browser.1dJyjArg/REPORT.md` and the independent audio check `/tmp/music-flow-artist-audio-independent.xwVczi52/check.log`.

Synthetic offline Linux tests cover the iTunes album fallback with fake providers and generated audio. They check consent, publication with the previous output kept until replacement, references to both providers, a newer MusicBrainz request, a changed order version, a changed source, an unsupported order, a MusicBrainz title, and a different iTunes edition. They also check a late iTunes response after a restart, a MusicBrainz request saved at the start of the application transaction, and request and preview history filled by another writer at admission. A handler test checks escaping, authentication, each separate consent, missing evidence and a storage failure without database detail.

These checks used synthetic data and a fake provider. They do not establish live-provider, real-media, player, production, power-loss or complete-suite acceptance. Two earlier journal fairness and concurrency tests remain failing; see [operations](OPERATIONS.md).
