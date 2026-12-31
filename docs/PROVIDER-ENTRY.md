# Provider entry evidence

These checks do not establish recording matches, deployment-network access or production acceptance.
[PROPOSAL.md](PROPOSAL.md) remains the product specification.

A stopped request or transport failure can leave a provider cooldown that needs investigation. The authenticated Overview, Songs and Repair pages name affected providers before a new request. It omits requests that are still active. When the query of the Songs page fails, full and partial error responses retain the warning if a provider is held or its status cannot be checked. The check does not change the cooldown or recover the provider. Focused offline checks passed in `/tmp/music-flow-provider-holds.log`; scoped static analysis passed in `/tmp/music-flow-provider-holds-vet.log`. The full and partial error paths passed `/tmp/music-flow-provider-error-final.log`; scoped web static analysis passed `/tmp/music-flow-provider-error-vet.log`. A browser rendered saved synthetic authenticated responses for the normal page and the partial error; neither check submitted a live form.

Repair shows a recovery form for each held provider whose marker it can read. With explicit consent, recovery replaces an interrupted (`pending`), unparseable or disabled cooldown with a 1-hour pause. The pause is deliberately conservative because the real provider backoff is unknown. The form needs the signed-in session, the form token and a same-origin request. Recovery is refused while that provider has an active request, when the saved marker changed after Repair showed it, and while a valid cooldown has not ended; a refusal changes nothing. Recovery sends no provider request and saves the old and new values in the `provider_cooldown_recoveries` table, which the app does not display. QQ Music recovery grants no access: permission and rights stay unverified, and each search still needs its own consent. Focused offline synthetic tests passed for all three providers; no live provider, browser or deployed service was checked. See [PROVIDER-COOLDOWN-RECOVERY-PLAN.md](PROVIDER-COOLDOWN-RECOVERY-PLAN.md).

## LRCLIB

LRCLIB is a plain and timed lyrics catalogue.
The [interface reference](https://lrclib.net/docs.txt) describes anonymous access and identifies `/api/v2/search` as beta.
Its [published interface terms](https://lrclib.net/developers/terms) permit anonymous access and require application identification and responsible pacing.
The [served terms text](https://lrclib.net/assets/TermsView-5d5e190f.js) identifies version `2026-09-30`.
It says interface permission does not grant third-party lyric rights.
The applicable basis for retaining, embedding and publishing lyrics remains unverified.

The Review page now offers a separately consented metadata-only summary search.
It sends the current title and artist to the fixed beta endpoint.
Results are source-bound, unapproved observations, not recording identity or permission to use lyrics.
The search fetches no lyric bodies and does not authorize processing.
A failed or empty retry keeps earlier results with their original query.
A request holds the store lock until response headers arrive, for at most the ten-second client timeout.
An interrupted request or a transport failure after dispatch can leave a durable cooldown marker that blocks further LRCLIB searches.
The recovery form on Repair replaces that marker with a 1-hour pause and sends no request. Preserve the database and its companions before any manual inspection.
Music Flow caches nonempty, validated results for one hour under the exact query. Reuse preserves the original observation time and requires a valid cooldown state. After an empty response, the next search asks LRCLIB again. An invalid cache entry records a failed attempt and preserves the earlier results.

Focused offline flow and web tests passed on the combined checkout: `/tmp/music-flow-lrclib-integrated.log`.
One public summary search through the candidate client returned 20 results: `/tmp/music-flow-lrclib-public-probe/probe.log`.
A saved authenticated-handler response rendered in a local browser with an unchecked search consent and escaped provider text.
That check did not submit a live form or establish assistive-technology support.
A follow-up independent review found three further issues in saved availability flags, interrupted cooldowns, and shared-form consent. Focused synthetic checks passed after the fixes in `/tmp/music-flow-provider-review-fix.log`. Further checks found null or missing saved search and result fields could lose evidence. The decoder now holds incompatible records; focused checks passed in `/tmp/music-flow-lrclib-null-fields-green.log`. A later follow-up reviewer timed out without a result.
This does not establish deployment access, lyric rights, real-media or player acceptance.

| Check | Result | Limit |
| --- | --- | --- |
| One identified public summary search | On 6 November 2026, the documented example returned Hypertext Transfer Protocol (HTTP) 200 and 20 results. | It used the development network, not the deployment network. |
| First returned summary | The documented metadata and availability fields had numeric, text and boolean values. | It contained no lyric-body fields. It does not establish matching or rights. |
| Content permission | Not established for permanent tags, sidecars, backups or rebuilds. | Interface access and software licences are not content permission. |

The one request used `GET https://lrclib.net/api/v2/search?track_name=I+Want+to+Live&artist_name=Borislav+Slavov`.
It identified the client as `music-flow/0.1 (https://henry.wang)`.
No lyrics, credentials, registration or private library data were requested.
The beta interface can change; this observation does not establish an immutable lyric revision.
Do not enable permanent lyric acquisition until applicable content-use conditions are established.

[Selected by-ID retrieval](LRCLIB-LYRIC-RETRIEVAL.md) requires the operator to record rights for each record and sends ambiguities to Review.

## Cover Art Archive

The [Cover Art Archive interface](https://musicbrainz.org/doc/Cover_Art_Archive/API) lists artwork for an exact MusicBrainz release. It also offers release-group artwork, which can come from a different edition. The release endpoint can redirect to an Internet Archive image; a client must validate every destination and limit the downloaded data. The documented `503` response can indicate rate limiting.

On 15 November 2026, one read-only request for the documented release example returned HTTP 307 to an `https://archive.org/` image. The request did not follow the redirect or download the image. It does not establish deployment-network access, the imported edition or broad availability.

On 16 November 2026, a read-only request to the documented release listing returned JSON for six images, including one designated front image. The response used numeric image identifiers, although the example in the interface reference shows strings. This check did not download image files or establish rights to use them. It does not establish artwork coverage or the identity of an imported edition.

The listing request itself returned a temporary redirect to an Internet Archive `index.json` for the same release. Internet Archive then redirected to a numbered archive server. The service can request this listing after a separate consent for an inspected release. It follows only validated HTTPS metadata paths for that release and does not fetch image URLs. The user must review identity and artwork rights separately.

A public example returned six summaries through the application client. Focused non-root tests covered consent, source and review changes, redirect validation, saved evidence, restart and link cancellation. An authenticated synthetic page showed the separate unchecked consent and escaped provider text. The page check used saved HTML, not a live submission. These checks do not establish broad coverage, player behavior or permission to use artwork.

Requests are serialized and spaced. The service holds the store lock until each response's headers arrive, for up to the client timeout. A stopped request or a transport failure after dispatch can leave a persistent cooldown marked `pending`; the recovery form on Repair replaces it with a 1-hour pause and sends no request. Keep the database and its companion files together for investigation.

A validated listing stays in the `cover_art_cache` table for one hour, keyed by the release identifier. A repeat observation of that release in that hour sends no request and saves the original observation time. On reuse, the saved release must match the requested release, and its image summaries must pass the listing checks. An inconsistent entry fails the observation and preserves the previous preview. A pending or invalid cooldown still refuses it. Failures and invalid listings are not cached.

```sh
curl --silent --show-error --max-time 12 --head 'https://coverartarchive.org/release/76df3287-6cda-33eb-8e9a-044b5e15ffdd/front'
```

The archive says it collects covers for archival use and advises users to [use images at their own risk](https://musicbrainz.org/doc/Cover_Art_Archive). That statement does not establish rights to embed a particular image. Review requires the user to write a rights basis for each selected image; the service does not verify that assertion.

### Exact image retrieval

Review offers one image from the current inspected release listing. Before a request, the operator records exact-edition evidence and a rights basis for retaining the image. A successful request stores validated bytes separately in SQLite. A separate action records the embedding rights basis for the displayed SHA-256 digest. Ordinary approval and rebuild require that exact permission. Each refresh requires a new retention basis and a new embedding decision for the fetched digest. A missing, changed or unauthorized staged image holds publication. The written evidence is a user assertion, not a legal or provider verification.

The client method `coverArtArchive.image` in `internal/flow/cover_art_archive.go` retrieves one original image by release and image identifier. It uses the documented `GET https://coverartarchive.org/release/<release>/<image>` endpoint. It never uses `front`, `back`, thumbnails, release groups or image URLs from a listing, because those can change or name another edition.

| Step | Rule |
| --- | --- |
| Identity | A lowercase canonical release identifier and a canonical decimal image identifier, checked before any request. |
| First redirect | HTTP 307 to `https://archive.org/download/mbid-<release>/mbid-<release>-<image>.<suffix>`. |
| Second redirect | HTTP 302 to `https://<ia or dn server>.<region>.archive.org/<n>/items/mbid-<release>/` and the same file name. |
| Final response | HTTP 200 only after both redirects. The suffix is `jpg` or `png`, with the matching `Content-Type`. |
| Bytes | At most 2 MiB, checked against `Content-Length` and while reading. |
| Image | The decoder must agree with the suffix. Each side is at most 6,000 pixels and the area at most 16,777,216 pixels; the whole image must decode. |
| Result | Release, image, format, dimensions, SHA-256 and validated bytes. Review stores the bytes outside the job snapshot. |

Redirect targets need HTTPS and no credentials, port, query, fragment or alternative path encoding. Thumbnails (`_thumb250`, `-250`), another image, another release and a changed suffix are refused. Requests share the listing client: one request at a time, one-second spacing, `Retry-After`, the persistent cooldown and the `pending` marker after a transport failure.

The redirect service can resolve a merged release during lookup and still build the image redirect with the identifier in the request. The user must review the current edition before requesting an image. The image redirect alone cannot establish that identity. [Upstream lookup](https://github.com/metabrainz/coverart_redirect/blob/c07cada5b7a1325d6859987461712b46144e18a8/artwork_redirect/request.py#L286-L314) and [redirect construction](https://github.com/metabrainz/coverart_redirect/blob/c07cada5b7a1325d6859987461712b46144e18a8/artwork_redirect/request.py#L476-L485).

Generated images exercise the expected second redirect and archive `Content-Type`. Live image responses remain unverified. The client accepts JPEG and PNG files. The decoders ignore bytes after a complete image.

Offline validation uses the synthetic fixture transport and generated JPEG and PNG images. It sends no network request:

```sh
go test -count=1 -run '^TestCoverArtImage' ./internal/flow
```

Run it inside the pinned Linux check image described in [Operations](OPERATIONS.md#checks); the package builds only on Linux. On 28 November 2026, the focused cover-art and provider-hold tests passed with no container network. A mutation check showed that removing the suffix binding or the side limit fails the tests. No public image was requested, so archive behavior, coverage and rights stay unverified.

## Required Chinese providers

### GitHub alternatives checked on 24 November 2026

The following projects describe their own capabilities.
The bounded search probes are recorded below.
The provider rules and content-use questions below still apply.

| Project | Reported scope | Fit and limits |
| --- | --- | --- |
| [music-lib v1.1.2](https://github.com/guohuiyuan/music-lib/tree/9090970e54527d382e4e5b2818c6b072e838d912) | Go library for QQ Music and NetEase song and album search, lyrics and other operations. | AGPL-3.0. Its [QQ search](https://github.com/guohuiyuan/music-lib/blob/9090970e54527d382e4e5b2818c6b072e838d912/qq/song.go) and [NetEase search](https://github.com/guohuiyuan/music-lib/blob/9090970e54527d382e4e5b2818c6b072e838d912/netease/netease.go) send cookies over HTTP. Its [request helper](https://github.com/guohuiyuan/music-lib/blob/9090970e54527d382e4e5b2818c6b072e838d912/utils/request.go) reads response bodies without a size limit. Do not integrate it unchanged. |
| [QQMusicApi](https://github.com/L-1124/QQMusicApi) | Python client for QQ Music interfaces. | GPL-3.0 or later; its README limits use to technical research. It adds a Python runtime to this Go application. |
| [netease-cloud-music](https://github.com/chaunsin/netease-cloud-music) | Go client and command-line tools for NetEase interfaces. | MIT; its README says personal learning only and warns that interfaces can change. It covers NetEase only. |
| [QQ Music official skill](https://github.com/tencentmusic/qqmusic-skills) and [NetEase official skills](https://github.com/NetEase/skills) | Provider-documented search routes. | Require separate provider credentials. QQ Music's documented personal-search terms and NetEase onboarding remain relevant. |
| [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi) | Earlier NetEase Node.js interface. | The maintainer says the repository is no longer maintained. |

The Go library is the most direct two-provider technical reference, but its transport and licence need review.
Do not send credentials over its HTTP endpoints or infer permission to save provider content from a successful search.

### music-lib search probe

On 24 November 2026, two searches per provider used `music-lib` v1.1.2 on the development Mac.
The probe used one public Chinese song title and artist, empty credentials and no private library data.
It called the library's song-search methods, with a 12-second request limit, a 1 MiB response limit and an allowlist for the two expected hosts.
Those safeguards were supplied by the probe and are not the library's default transport.
No lyrics, artwork or media were requested.
The logs and probe source are in `/tmp/music-flow-provider-probe.FM3z65Bj/`.

| Provider | Responses | Returned results | First result in the second search |
| --- | --- | --- | --- |
| QQ Music | HTTP 200, provider code 0 | 10 in both searches | The requested artist and title; album and duration were present. |
| NetEase | HTTP 200, provider code 200 | 1, then 4 | A cover by a different artist; album and duration were present. |

The different NetEase counts have no established cause.
The library's [search code](https://github.com/guohuiyuan/music-lib/blob/9090970e54527d382e4e5b2818c6b072e838d912/netease/song.go) filters results based on playback availability.
Both provider search paths use unencrypted HTTP and set a random IP header.
These probes do not establish recording identity, deployment-network access, broad coverage, authenticated access or permission for permanent output.

### Other client probes

On 24 November 2026, [QQMusicApi](https://github.com/L-1124/QQMusicApi/tree/3791254d56f9cac683ab1729b105c49ea53065ed) v0.9.0 returned five song results for one public title-and-artist search, with HTTP 200 and provider code 0.
The provider reported 828 total results; the first result matched the requested title and artist.
The client first obtained a synthetic device identifier and an anonymous session through two Tencent endpoints.
A guarded transport permitted those requests and the search, blocked account credentials and redirects, and limited each response to 512 KiB.
Its separate quick-search suggestion method returned no songs for one query, with HTTP 200 and provider code 0.
Evidence: `/tmp/qqmusic-public-probe-20261124/song-search-live.log` and `/tmp/qqmusic-public-probe-20261124/probe.log`.

For [netease-cloud-music](https://github.com/chaunsin/netease-cloud-music/tree/77f510b48f9f7956f83fcf7fe8bdb348ae6ab92b), the built-in `SearchDefault` returned six default search suggestions with provider code 200.
It does not search for a caller's song title.
The inspected revision has no built-in song-search method; a custom call through its Linux request interface received HTTP 200 and a JSON body with provider code 200, but the client failed with `LinuxApiDecrypt: aesDecrypt: encode: encoding/hex: invalid byte: U+007B '{'`.
The custom request used the song-search shape from `music-lib`; it is not a built-in endpoint of this client.
Both probes used no account credentials and a bounded HTTPS transport with certificate verification.
The client's [default transport](https://github.com/chaunsin/netease-cloud-music/blob/77f510b48f9f7956f83fcf7fe8bdb348ae6ab92b/api/api.go) disables certificate verification, so the probe replaced it.
Evidence: `/tmp/music-flow-other-providers.hvPufpju/default-search.log` and `/tmp/music-flow-other-providers.hvPufpju/probe-identity.log`.

The default-branch commits inspected were dated 7 November 2026 for QQMusicApi, 9 November for the NetEase Go client, 25 June for the QQ Music skill, and 31 March for the NetEase skills.
These dates indicate recent source changes, not confirmed support or working functionality.
The original [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi) is archived and says it is no longer maintained.

QQ Music now offers consented, unapproved candidate searches in Review. It does not supply lyrics or establish identity, processing permission or content rights. NetEase is deferred to a future release and is not connected. See [QQ Music search integration](QQ-MUSIC-PLAN.md) for tests and licence limits.
Their verified access constraints and unresolved content-use conditions are in [Operations](OPERATIONS.md#required-chinese-provider-entry-checks).
The user chose to evaluate and use the approach in [music-tag-web](https://github.com/xhongc/music-tag-web) without contacting the providers first.
This choice does not establish provider permission or third-party content rights.
Verify the exact interface and its behavior before implementation; keep unsupported behavior and failures visible.

### QQ Music reference probe

The inspected [reference commit](https://github.com/xhongc/music-tag-web/blob/6105d8eba4535c04e0b1c0b09802949ba27445a9/applications/task/services/qm.py) uses a desktop-search request without explicit account credentials.
Two bounded public-title probes used that request shape without credentials or private library data.
Both returned HTTP 200 with empty result lists.
The second returned top-level code `0` and service code `2001`; the meaning of `2001` is not established.
No lyrics or artwork were requested.
These responses do not establish a working search, matching coverage or deployment-network access.

### QQ Music personal search gateway

The [QQ Music agent gateway documentation](https://github.com/tencentmusic/qqmusic-skills/tree/2ddf885da49ed820ba171ebea607588e63249ae1/qqmusic) describes an account-bound key and a personal song-search interface. It limits use to personal music queries and prohibits unauthorized bulk collection, data mining and business analysis. It does not specify a numeric request rate.

One bounded development-network request to its documented search endpoint, without a key or private library data, returned HTTP 200 with `ret: 11534343` and `msg: unauthorized`. A client must check the gateway error fields as well as the HTTP status. The documented song results include song and singer names but do not document duration or edition. They cannot establish recording or edition identity on their own.

The gateway's key route is separate from the [developer-platform registration form](https://y.qq.com/music_developer/assets/index-BjX5h1kl.js). That form says the developer platform does not currently accept individual developers and requests a business invitation. Do not infer that this restriction applies to the gateway.

No key was obtained or configured. A successful authenticated response, deployed-network behavior, applicable content rights and permission for the intended library workflow remain unverified. This evidence does not establish a working provider integration or authorize automated bulk enrichment.

### NetEase reference probe

The inspected [reference client](https://github.com/xhongc/music-tag-web/blob/6105d8eba4535c04e0b1c0b09802949ba27445a9/applications/task/services/music_resource.py) uses a locally encoded consumer search request.
One bounded public-title probe reproduced the documented source's request structure without cookies, credentials or private library data.
It returned HTTP 200, code `50000005` and no results; the code's meaning and wire compatibility remain unverified.
No lyrics or artwork were requested.
This response does not establish a working search, matching coverage or deployment-network access.

The provider's [official CLI page](https://music.163.com/st/ncmcli) describes song, artist and album search through its open platform. Its [official skills repository](https://github.com/NetEase/skills) says all CLI commands require an application ID and private key from developer onboarding. The [package registry](https://registry.npmjs.org/@music163%2fncm-cli/latest) identifies CLI version `0.1.7` and declares an MIT software licence. This does not establish content rights, permitted permanent output, service availability or an implemented Go interface. No onboarding, sign-in, credentials or provider search was performed for this check.

### Terms and code reuse

[QQ Music's terms](https://y.qq.com/i/user_terms.html), section 5.1.1, restrict unauthorized automated acquisition and third-party software.
[NetEase's terms](https://y.music.163.com/g/yida/36a81250504747a19283b29e4e9ff38c), section 8.5, restrict unauthorized third-party integrations and copying interaction data.
The applicable agreements, exceptions and content rights for this project remain unverified.

The reference's [README](https://github.com/xhongc/music-tag-web/blob/6105d8eba4535c04e0b1c0b09802949ba27445a9/README.md) asks users to remove generated copyrighted data within 24 hours.
That condition conflicts with permanent outputs; its applicability to independently implemented requests remains unverified.
The reference's licence file contains the GNU General Public License, version 3.
Its README also states additional restrictions and says those restrictions prevail in a conflict.
The resulting code-licence position is unresolved; do not copy its implementation without a separate assessment.

## Authorization routes

| Provider | Verified public route | Remaining gate |
| --- | --- | --- |
| QQ Music | Its [agent gateway](https://github.com/tencentmusic/qqmusic-skills/tree/2ddf885da49ed820ba171ebea607588e63249ae1/qqmusic) describes account-bound personal searches. Its separate [developer platform](https://y.qq.com/music_developer/) publishes `qmopen@tencent.com` as a contact. | A successful authenticated search and permission for this library workflow remain unverified. The user declined provider outreach. |
| NetEase Cloud Music | Its [official instructions](https://github.com/NetEase/skills/blob/master/netease-music-cli/SKILL.md) link an [individual developer application](https://developer.music.163.com/st/developer/apply/account?type=INDIVIDUAL). Its [licensing cooperation page](https://y.music.163.com/g/yida/f60e4d18c2284687934a7354dc0da4a9) offers a separate inquiry route. | The user chose the reference approach. The applicable service contract and permanent content rights remain unverified. |
| LRCLIB | Its [terms](https://lrclib.net/developers/terms) permit anonymous interface access and explicitly exclude third-party lyric rights. | Establish applicable rights for permanent tags, sidecars, backups and rebuilds. Interface registration does not grant those rights. |

The [LRCLIB interface reference](https://lrclib.net/docs.txt) says registration provides higher rate limits.
Its [served terms](https://lrclib.net/assets/TermsView-5d5e190f.js) say registration does not provide higher limits.
This conflict remains unresolved; do not rely on increased registered-client limits.
No credentials, sign-ins, registration, messages or private library data were used in these checks.
