# Provider entry evidence

These checks do not establish recording matches, deployment-network access or production acceptance.
[PROPOSAL.md](PROPOSAL.md) remains the product specification.

A stopped request or transport failure can leave a provider cooldown that needs investigation. The authenticated Jobs page names affected providers before a new request. It omits requests that are still active. When the Jobs query fails, full and partial error responses retain the warning if a provider is held or its status cannot be checked. The check does not change the cooldown or recover the provider. Focused offline checks passed in `/tmp/music-flow-provider-holds.log`; scoped static analysis passed in `/tmp/music-flow-provider-holds-vet.log`. The full and partial error paths passed `/tmp/music-flow-provider-error-final.log`; scoped web static analysis passed `/tmp/music-flow-provider-error-vet.log`. A browser rendered saved synthetic authenticated responses for the normal page and the partial error; neither check submitted a live form.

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
There is no supported in-app recovery for that marker yet; preserve the database and its companions.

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

## Cover Art Archive

The [Cover Art Archive interface](https://musicbrainz.org/doc/Cover_Art_Archive/API) lists artwork for an exact MusicBrainz release. It also offers release-group artwork, which can come from a different edition. The release endpoint can redirect to an Internet Archive image; a client must validate every destination and limit the downloaded data. The documented `503` response can indicate rate limiting.

On 15 November 2026, one read-only request for the documented release example returned HTTP 307 to an `https://archive.org/` image. The request did not follow the redirect or download the image. It does not establish deployment-network access, the imported edition or broad availability.

On 16 November 2026, a read-only request to the documented release listing returned JSON for six images, including one designated front image. The response used numeric image identifiers, although the example in the interface reference shows strings. This check did not download image files or establish rights to use them. It does not establish artwork coverage or the identity of an imported edition.

The listing request itself returned a temporary redirect to an Internet Archive `index.json` for the same release. Internet Archive then redirected to a numbered archive server. The service can request this listing after a separate consent for an inspected release. It follows only validated HTTPS metadata paths for that release and does not fetch image URLs. The user must review identity and artwork rights separately.

A public example returned six summaries through the application client. Focused non-root tests covered consent, source and review changes, redirect validation, saved evidence, restart and link cancellation. An authenticated synthetic page showed the separate unchecked consent and escaped provider text. The page check used saved HTML, not a live submission. These checks do not establish broad coverage, player behavior or permission to use artwork.

Requests are serialized and spaced. The service holds the store lock until each response's headers arrive, for up to the client timeout. A stopped request or a transport failure after dispatch can leave a persistent cooldown marked `pending`; there is no in-app recovery for that state. Keep the database and its companion files together for investigation. Artwork download, selection, embedding and rights checks remain unimplemented.

```sh
curl --silent --show-error --max-time 12 --head 'https://coverartarchive.org/release/76df3287-6cda-33eb-8e9a-044b5e15ffdd/front'
```

The archive says it collects covers for archival use and advises users to [use images at their own risk](https://musicbrainz.org/doc/Cover_Art_Archive). That statement does not establish rights to embed a particular image. Artwork acquisition and permission checks remain unimplemented.

## Required Chinese providers

QQ Music and NetEase remain required and unconnected.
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
