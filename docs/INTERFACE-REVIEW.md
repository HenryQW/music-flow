# Music Flow interface review

## Changes by branch

| Branch | Operator workflow | Review evidence |
| --- | --- | --- |
| `feat/compact-jobs` | Open a track from Jobs, review primary fields, and approve it. Published rows keep maintenance tools in a disclosure. | [Ordinary and batch approval tests](../internal/web/initial_test.go) |
| `feat/review-field-sources` | See which fields agree with the selected catalogue entry. Edit a field and inspect its origin. | [Source comparison tests](../internal/web/review_sources_test.go) |
| `feat/operator-review-navigation` | Save before opening a specialist page, select a batch, control processing, and return to historical results. | [Navigation tests](../internal/web/navigation_test.go) and [saved batch navigation](../internal/web/primary_draft_batch_test.go) |

## Review coverage

The inventory below covers the registered HTTP methods in `internal/web/server.go` at `c4d5364`. GET reads a page or resource. POST submits an action. A method count measures reachable operations. It does not measure browser test coverage.

| Area | GET | POST | Distinct paths | Interaction reviewed |
| --- | ---: | ---: | ---: | --- |
| Session, assets and health | 3 | 2 | 4 | Sign in, expire a session, sign out, load shared assets and check process health. |
| Jobs, discovery and recovery | 6 | 7 | 10 | Scan, poll progress, expand track controls, retry a failed operation, review a hold and recover an interrupted scan. |
| Review, identity and first approval | 24 | 58 | 61 | Open the next track, edit metadata, compare sources, search providers, choose evidence, link a source and approve. |
| Published track maintenance | 12 | 18 | 19 | Inspect output, correct a wrong match, revise tags, review lyrics, refresh evidence or convert text. |
| Editions and release actions | 13 | 30 | 37 | Compare releases, inspect tracks, manage membership, prepare a correction and apply the exact preview. |
| Reviewed initial library | 2 | 2 | 4 | Select eligible reviews, preview the selection, inspect one member and approve the frozen set. |
| History and versions | 3 | 0 | 3 | Find former titles, inspect matching decisions and open a specific metadata version. |
| Settings and automation | 2 | 4 | 5 | Configure the worker, set source priority, control matching and inspect automatic intake results. |
| **Total** | **65** | **121** | **143** | The separate Lidarr notification receiver has its own machine credentials. |

The combined changes add a read view for field policies and three submitted actions for saving primary fields, updating the profile and pausing or resuming the worker. The resulting 190 method registrations cover 146 paths.

The 64 baseline templates contain 138 forms, 195 buttons, 22 selects, 97 text areas, 577 input declarations, 162 disclosures and 334 links. These are counts in template source. Conditional rendering and repeated rows determine which controls appear on a particular track.

## Approval paths

```mermaid
flowchart LR
  file[Imported track] --> review[Review and edit]
  review --> individual[Approve one track]
  review --> batch[Save batch evidence]
  batch --> preview[Preview selected revisions]
  preview --> consent[Approve selection]
  individual --> queue[Processing queue]
  consent --> queue
  review --> search[Search or inspect evidence]
  search --> review
```

## Interaction decisions

Two reviewers traced the track editor and operator workflows. An independent Opus High review challenged their proposals. The second review agreed on the following decisions after checking the product rules. The [decision record](decisions/2026-12-02-interface-review.md) gives the alternatives and consequences.

| Workflow | Decision | Reason |
| --- | --- | --- |
| Jobs and discovery | Keep healthy scans compact. Show recovery instructions when a scan fails or reports staging entries. | Operators can reach tracks immediately and still see the action for an exception. |
| Published jobs | Put maintenance actions in an expandable row. Keep its state through polling. | Long action lists squeezed the title and path on narrow screens. |
| Individual approval | Show six primary fields. Group disc and track under Album position. Keep the ordinary approval timestamp. | The position fields travel to the published library. A routine approval needs no written identity note. |
| Metadata sources | Summarize agreement once. Show differences alongside each editable value. | A catalogue comparison and the origin of the outgoing value answer different questions. |
| Manual matching | Put search first when a track still needs a match. Put the editor first after selection. | The next useful action changes with the track state. |
| Specialist review | Save primary edits before opening a named specialist page. Identify pending choices before leaving. | The user can return to saved values without approving a track. |
| Field policies | Keep Lock and Exclude independent. Support ordinary forms when scripts are unavailable. | Lock protects published values. Exclude controls matching inputs. |
| Initial library | Keep per-track batch evidence. Let users select visible eligible rows and preview explicit revisions. | The final approval applies to the reviewed selection. |
| Release requests and capacity holds | The named submit button records the action. Keep independent evidence choices and the external-writer acknowledgement. | Pressing Apply cannot establish that another program stopped writing. |
| Active intake | Name the activation action and link the dry-run report. Recommend a dry run before activation. | The policy permits direct activation with explicit consent. |
| Worker controls | Pause or resume with the current settings revision. | An old form must preserve intervening profile edits. |
| History and navigation | Link directly to an exact version and preserve its search return path. Share navigation and skip links on standalone pages. | Historical titles can differ from the current title. Keyboard users need a direct path to the page content. |
| Identity, refresh and publication | Keep independent attestations unchecked. Preserve observation, preview and application as distinct steps. | Each step uses evidence from the preceding one. |
| Deferred suggestions | Defer automatic position sorting and cross-source comparison. | Imported positions can be unverified. The review established no benefit for another comparison screen. |

The route inventory covers source inspection. Browser checks exercise representative journeys and state transitions. They cannot establish coverage of every conditional control or live provider response.

## Browser verification

Chrome exercised the following journeys with synthetic tracks and offline providers. The tested pages fit viewports of 1440, 390 and 320 pixels without horizontal page scrolling.

| Journey | Observed result |
| --- | --- |
| Edit an imported title | The source changed to `Your edit`. Reloading restored `Imported` for the unsaved edit. |
| Inspect a matched track | The editor showed that three of six values agreed. It kept the proposed source separate from the saved catalogue value. |
| Open the date specialist | Returning to the editor preserved the completed batch review and its eligible revision. |
| Approve one track | Jobs showed the queued track. History linked to the approved metadata at revision 2. |
| Approve a selection | The visible preview and confirmation buttons queued the selected track at its reviewed revision. |

Linux request tests cover the subsequent fixes for cleared evidence and repeated revisions. The browser fixture bypassed external providers and audio publication. Browser coverage applies to these journeys in Chrome. The source index covers all 66 final templates.

The reviewed Linux candidate passed all 16 flow test groups. Its command package passed, and the test image provided `ffmpeg`, `ffprobe`, `fpcalc` and `opencc`. Formatting and `go vet ./...` passed. The complete final web package passed in 315.484 seconds after an earlier web group failed. The results are recorded in `/tmp/music-flow-night-reviewed-suite.log`, `/tmp/music-flow-overnight-final-other.log` and `/tmp/music-flow-overnight-fixed-web.log`.

## Route and template index

The index lists the combined implementation. The preceding decisions apply across methods that share an interaction. The method column distinguishes opening a page from submitting a form.

### Jobs, discovery and recovery

| Path | Methods |
| --- | --- |
| `/action` | POST |
| `/jobs` | GET |
| `/jobs/capacity-hold` | GET, POST |
| `/jobs/status` | GET |
| `/journal/archive` | GET, POST |
| `/notifications/lidarr/action` | POST |
| `/providers/cooldown/recover` | POST |
| `/scan` | POST |
| `/scan-recovery` | GET, POST |
| `/{$}` | GET |

### Track review, evidence and source identity

| Path | Methods |
| --- | --- |
| `/approve` | POST |
| `/approve/next` | POST |
| `/link` | GET, POST |
| `/link/cancel` | GET, POST |
| `/review` | GET |
| `/review/acoustid` | POST |
| `/review/artists/resolve` | POST |
| `/review/classical` | GET, POST |
| `/review/classification` | POST |
| `/review/collection` | GET, POST |
| `/review/collection-observation` | GET, POST |
| `/review/convert-album-artist` | GET, POST |
| `/review/convert-album-title` | GET, POST |
| `/review/convert-artist` | GET, POST |
| `/review/convert-genre` | GET, POST |
| `/review/convert-title` | GET, POST |
| `/review/date` | GET, POST |
| `/review/edition` | GET, POST |
| `/review/field-policy` | GET, POST |
| `/review/genre` | GET, POST |
| `/review/identity` | POST |
| `/review/initial` | POST |
| `/review/instrumental/discard` | POST |
| `/review/itunes-album` | GET, POST |
| `/review/itunes-album-artist` | GET, POST |
| `/review/itunes-artist` | POST |
| `/review/itunes-artist/discard` | POST |
| `/review/itunes-date` | GET, POST |
| `/review/itunes-edition` | GET, POST |
| `/review/itunes-title` | POST |
| `/review/lookup` | POST |
| `/review/lrclib` | POST |
| `/review/lyrics` | POST |
| `/review/match-term` | POST |
| `/review/musicbrainz` | POST |
| `/review/next` | GET |
| `/review/qqmusic` | POST |
| `/review/recordings` | POST |
| `/review/recordings/album-artist` | POST |
| `/review/recordings/album-title` | POST |
| `/review/recordings/artists` | POST |
| `/review/recordings/cover-art` | GET, POST |
| `/review/recordings/date` | POST |
| `/review/recordings/genres` | GET, POST |
| `/review/recordings/identifiers` | GET, POST |
| `/review/recordings/identity` | POST |
| `/review/recordings/links` | GET, POST |
| `/review/recordings/relationship-fields` | POST |
| `/review/recordings/relationships` | POST |
| `/review/recordings/release` | POST |
| `/review/recordings/select` | POST |
| `/review/recordings/title` | POST |
| `/review/recordings/track-credit` | POST |
| `/review/relationships` | POST |
| `/review/release-values` | POST |
| `/review/resolve-titles` | POST |
| `/review/save-primary` | POST |
| `/review/search-variant/preview` | POST |
| `/review/search-variant/search` | POST |
| `/review/select` | POST |
| `/review/title` | POST |
| `/review/tracklists` | GET |

### Worker settings and automatic intake

| Path | Methods |
| --- | --- |
| `/automation` | GET |
| `/settings` | GET, POST |
| `/settings/auto-match` | POST |
| `/settings/automation` | POST |
| `/settings/priority` | POST |
| `/settings/profile` | POST |
| `/settings/worker` | POST |

### Published track maintenance

| Path | Methods |
| --- | --- |
| `/convert-artist` | GET, POST |
| `/convert-genre` | GET, POST |
| `/convert-title` | GET, POST |
| `/correct-genre` | GET, POST |
| `/correct-track` | GET, POST |
| `/identifiers` | GET, POST |
| `/instrumental` | GET, POST |
| `/lyrics` | GET, POST |
| `/lyrics/apply` | POST |
| `/lyrics/policy` | GET, POST |
| `/lyrics/policy/withdraw-instrumental` | POST |
| `/outputs` | GET |
| `/outputs/retain` | POST |
| `/refresh` | GET, POST |
| `/refresh/apply` | POST |
| `/refresh/artist` | POST |
| `/refresh/artists/apply` | POST |
| `/refresh/artists/preview` | POST |
| `/wrong-match` | GET, POST |

### Sessions and service resources

| Path | Methods |
| --- | --- |
| `/healthz` | GET |
| `/login` | GET, POST |
| `/logout` | POST |
| `/static/` | GET |

### Track history and versions

| Path | Methods |
| --- | --- |
| `/history` | GET |
| `/match-history` | GET |
| `/versions` | GET |

### Initial library selection and batch approval

| Path | Methods |
| --- | --- |
| `/initial` | GET |
| `/initial/apply` | POST |
| `/initial/member` | GET |
| `/initial/preview` | POST |

### Edition membership, layout and metadata

| Path | Methods |
| --- | --- |
| `/release` | GET, POST |
| `/release/album-artist-refresh` | GET |
| `/release/album-artist-refresh/apply` | POST |
| `/release/album-artist-refresh/preview` | POST |
| `/release/album-refresh` | GET |
| `/release/album-refresh/apply` | POST |
| `/release/album-refresh/observe` | POST |
| `/release/album-refresh/preview` | POST |
| `/release/album-title-fallback` | GET |
| `/release/album-title-fallback/apply` | POST |
| `/release/album-title-fallback/observe` | POST |
| `/release/album-title-fallback/preview` | POST |
| `/release/composers` | GET, POST |
| `/release/convert-album` | POST |
| `/release/convert-album-artist` | POST |
| `/release/convert-album-artist/apply` | POST |
| `/release/convert-album/apply` | POST |
| `/release/correct` | GET, POST |
| `/release/correct-date` | POST |
| `/release/correct-date/apply` | POST |
| `/release/correct/apply` | POST |
| `/release/date-application` | GET |
| `/release/date-application/apply` | POST |
| `/release/date-application/preview` | POST |
| `/release/date-observation` | GET, POST |
| `/release/itunes-album-artist-refresh` | GET |
| `/release/itunes-album-artist-refresh/apply` | POST |
| `/release/itunes-album-artist-refresh/observe` | POST |
| `/release/itunes-album-artist-refresh/preview` | POST |
| `/release/itunes-album-refresh` | GET |
| `/release/itunes-album-refresh/apply` | POST |
| `/release/itunes-album-refresh/observe` | POST |
| `/release/itunes-album-refresh/preview` | POST |
| `/release/layout` | GET, POST |
| `/release/layout/position` | POST |
| `/release/leave` | GET, POST |
| `/releases` | GET |

The machine-authenticated receiver accepts Lidarr notifications at `/notifications/lidarr`. Its operator action appears in the Jobs section.

### Template controls

Counts describe declarations in each template. Shared fragments, conditional branches and repeated items affect the rendered page. Inputs include hidden identifiers and request tokens.

| Template | Forms | Buttons | Selects | Text areas | Inputs | Disclosures | Links |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [`album_title_fallback.html`](../internal/web/templates/album_title_fallback.html) | 3 | 3 | 0 | 2 | 11 | 3 | 1 |
| [`artist_priority.html`](../internal/web/templates/artist_priority.html) | 0 | 3 | 0 | 2 | 1 | 2 | 1 |
| [`auto_match.html`](../internal/web/templates/auto_match.html) | 1 | 2 | 0 | 0 | 2 | 1 | 2 |
| [`capacity_hold.html`](../internal/web/templates/capacity_hold.html) | 1 | 1 | 0 | 1 | 4 | 0 | 2 |
| [`chinese_artist.html`](../internal/web/templates/chinese_artist.html) | 2 | 2 | 1 | 1 | 8 | 1 | 2 |
| [`chinese_title.html`](../internal/web/templates/chinese_title.html) | 2 | 2 | 0 | 1 | 8 | 1 | 2 |
| [`classical_mapping.html`](../internal/web/templates/classical_mapping.html) | 1 | 1 | 0 | 1 | 5 | 1 | 1 |
| [`classification.html`](../internal/web/templates/classification.html) | 0 | 3 | 1 | 2 | 1 | 2 | 0 |
| [`edition_reuse.html`](../internal/web/templates/edition_reuse.html) | 3 | 3 | 1 | 1 | 18 | 5 | 4 |
| [`field_policy.html`](../internal/web/templates/field_policy.html) | 0 | 0 | 0 | 0 | 2 | 1 | 1 |
| [`first_chinese_album_artist.html`](../internal/web/templates/first_chinese_album_artist.html) | 3 | 3 | 1 | 4 | 12 | 1 | 1 |
| [`first_chinese_album_title.html`](../internal/web/templates/first_chinese_album_title.html) | 3 | 3 | 0 | 3 | 13 | 1 | 1 |
| [`first_chinese_artist.html`](../internal/web/templates/first_chinese_artist.html) | 3 | 3 | 1 | 2 | 12 | 1 | 1 |
| [`first_chinese_genre.html`](../internal/web/templates/first_chinese_genre.html) | 5 | 5 | 0 | 3 | 22 | 0 | 2 |
| [`first_chinese_title.html`](../internal/web/templates/first_chinese_title.html) | 3 | 3 | 0 | 2 | 12 | 1 | 1 |
| [`first_date.html`](../internal/web/templates/first_date.html) | 2 | 2 | 0 | 1 | 11 | 1 | 1 |
| [`first_genre.html`](../internal/web/templates/first_genre.html) | 4 | 4 | 0 | 2 | 21 | 1 | 4 |
| [`genre_correction.html`](../internal/web/templates/genre_correction.html) | 1 | 1 | 0 | 1 | 5 | 1 | 6 |
| [`initial.html`](../internal/web/templates/initial.html) | 2 | 5 | 0 | 1 | 5 | 5 | 7 |
| [`instrumental.html`](../internal/web/templates/instrumental.html) | 2 | 2 | 0 | 1 | 9 | 1 | 4 |
| [`itunes_album_artist.html`](../internal/web/templates/itunes_album_artist.html) | 3 | 3 | 0 | 3 | 15 | 1 | 1 |
| [`itunes_album_refresh.html`](../internal/web/templates/itunes_album_refresh.html) | 3 | 3 | 0 | 2 | 9 | 4 | 0 |
| [`itunes_album_title.html`](../internal/web/templates/itunes_album_title.html) | 3 | 3 | 0 | 2 | 15 | 1 | 2 |
| [`itunes_date.html`](../internal/web/templates/itunes_date.html) | 3 | 3 | 0 | 1 | 14 | 2 | 1 |
| [`itunes_edition.html`](../internal/web/templates/itunes_edition.html) | 2 | 2 | 0 | 2 | 9 | 5 | 5 |
| [`itunes_release_artist.html`](../internal/web/templates/itunes_release_artist.html) | 3 | 3 | 0 | 3 | 13 | 2 | 0 |
| [`lidarr.html`](../internal/web/templates/lidarr.html) | 1 | 2 | 0 | 0 | 4 | 1 | 2 |
| [`link_cancel.html`](../internal/web/templates/link_cancel.html) | 1 | 1 | 0 | 0 | 5 | 0 | 4 |
| [`lrclib.html`](../internal/web/templates/lrclib.html) | 0 | 0 | 0 | 0 | 0 | 1 | 0 |
| [`lyric_policy.html`](../internal/web/templates/lyric_policy.html) | 2 | 2 | 0 | 0 | 8 | 1 | 5 |
| [`manual_match.html`](../internal/web/templates/manual_match.html) | 0 | 8 | 2 | 1 | 0 | 1 | 3 |
| [`match_history.html`](../internal/web/templates/match_history.html) | 0 | 0 | 0 | 0 | 0 | 1 | 8 |
| [`native_field_policy.html`](../internal/web/templates/native_field_policy.html) | 1 | 1 | 3 | 0 | 4 | 0 | 1 |
| [`navigation.html`](../internal/web/templates/navigation.html) | 2 | 2 | 0 | 0 | 2 | 0 | 15 |
| [`pages.html`](../internal/web/templates/pages.html) | 42 | 69 | 10 | 23 | 168 | 49 | 187 |
| [`partial_identifier_review.html`](../internal/web/templates/partial_identifier_review.html) | 1 | 1 | 0 | 0 | 4 | 1 | 2 |
| [`provider_album.html`](../internal/web/templates/provider_album.html) | 3 | 3 | 0 | 2 | 9 | 4 | 1 |
| [`provider_album_artist.html`](../internal/web/templates/provider_album_artist.html) | 2 | 2 | 0 | 3 | 6 | 3 | 1 |
| [`provider_date_application.html`](../internal/web/templates/provider_date_application.html) | 1 | 1 | 0 | 0 | 3 | 2 | 1 |
| [`provider_date_observation.html`](../internal/web/templates/provider_date_observation.html) | 3 | 3 | 0 | 0 | 9 | 3 | 1 |
| [`published_artist_refresh.html`](../internal/web/templates/published_artist_refresh.html) | 2 | 2 | 0 | 2 | 10 | 3 | 1 |
| [`published_chinese_genre.html`](../internal/web/templates/published_chinese_genre.html) | 2 | 2 | 1 | 1 | 8 | 1 | 2 |
| [`qqmusic.html`](../internal/web/templates/qqmusic.html) | 0 | 0 | 0 | 0 | 0 | 1 | 0 |
| [`recording_album_title.html`](../internal/web/templates/recording_album_title.html) | 0 | 2 | 0 | 5 | 0 | 0 | 1 |
| [`recording_cover_art.html`](../internal/web/templates/recording_cover_art.html) | 1 | 1 | 0 | 0 | 5 | 1 | 1 |
| [`recording_date.html`](../internal/web/templates/recording_date.html) | 0 | 1 | 0 | 1 | 0 | 1 | 0 |
| [`recording_genres.html`](../internal/web/templates/recording_genres.html) | 4 | 4 | 1 | 1 | 19 | 3 | 3 |
| [`recording_identity.html`](../internal/web/templates/recording_identity.html) | 0 | 2 | 1 | 3 | 0 | 4 | 3 |
| [`recording_inspection.html`](../internal/web/templates/recording_inspection.html) | 0 | 6 | 0 | 0 | 1 | 2 | 1 |
| [`recording_relationship.html`](../internal/web/templates/recording_relationship.html) | 0 | 1 | 0 | 0 | 0 | 2 | 0 |
| [`recording_relationship_choice.html`](../internal/web/templates/recording_relationship_choice.html) | 0 | 2 | 0 | 1 | 1 | 2 | 0 |
| [`recording_release_links.html`](../internal/web/templates/recording_release_links.html) | 1 | 1 | 0 | 0 | 5 | 1 | 1 |
| [`recording_search.html`](../internal/web/templates/recording_search.html) | 0 | 4 | 0 | 0 | 0 | 1 | 1 |
| [`recording_title.html`](../internal/web/templates/recording_title.html) | 0 | 1 | 0 | 1 | 0 | 1 | 0 |
| [`recovery.html`](../internal/web/templates/recovery.html) | 1 | 1 | 0 | 0 | 3 | 0 | 4 |
| [`relationship_draft.html`](../internal/web/templates/relationship_draft.html) | 0 | 3 | 0 | 1 | 3 | 4 | 0 |
| [`release_arrival.html`](../internal/web/templates/release_arrival.html) | 0 | 0 | 0 | 0 | 0 | 1 | 0 |
| [`release_composer.html`](../internal/web/templates/release_composer.html) | 6 | 6 | 2 | 8 | 16 | 2 | 1 |
| [`release_layout.html`](../internal/web/templates/release_layout.html) | 2 | 2 | 0 | 0 | 10 | 3 | 4 |
| [`release_reuse.html`](../internal/web/templates/release_reuse.html) | 0 | 2 | 0 | 0 | 3 | 1 | 0 |
| [`scan_recovery.html`](../internal/web/templates/scan_recovery.html) | 2 | 2 | 0 | 0 | 8 | 1 | 7 |
| [`track_correction.html`](../internal/web/templates/track_correction.html) | 1 | 1 | 0 | 2 | 6 | 12 | 5 |
| [`track_credit.html`](../internal/web/templates/track_credit.html) | 0 | 1 | 0 | 0 | 0 | 2 | 0 |
| [`track_versions.html`](../internal/web/templates/track_versions.html) | 1 | 1 | 0 | 0 | 1 | 1 | 6 |
| [`tracklist_review.html`](../internal/web/templates/tracklist_review.html) | 0 | 0 | 0 | 0 | 0 | 1 | 3 |
| [`wrong_match.html`](../internal/web/templates/wrong_match.html) | 1 | 1 | 0 | 0 | 3 | 0 | 2 |
