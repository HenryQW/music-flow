# Provider entry evidence

These checks do not establish recording matches, deployment-network access or production acceptance.
[PROPOSAL.md](PROPOSAL.md) remains the product specification.

## LRCLIB

LRCLIB is a plain and timed lyrics catalogue.
The [interface reference](https://lrclib.net/docs.txt) describes anonymous access and identifies `/api/v2/search` as beta.
Its [published interface terms](https://lrclib.net/developers/terms) permit anonymous access and require application identification and responsible pacing.
The [served terms text](https://lrclib.net/assets/TermsView-5d5e190f.js) identifies version `2026-09-30`.
It says interface permission does not grant third-party lyric rights.
The applicable basis for retaining, embedding and publishing lyrics remains unverified.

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

### NetEase reference probe

The inspected [reference client](https://github.com/xhongc/music-tag-web/blob/6105d8eba4535c04e0b1c0b09802949ba27445a9/applications/task/services/music_resource.py) uses a locally encoded consumer search request.
One bounded public-title probe reproduced the documented source's request structure without cookies, credentials or private library data.
It returned HTTP 200, code `50000005` and no results; the code's meaning and wire compatibility remain unverified.
No lyrics or artwork were requested.
This response does not establish a working search, matching coverage or deployment-network access.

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
| QQ Music | Its [developer platform](https://y.qq.com/music_developer/) publishes `qmopen@tencent.com` as a contact. Its [registration form](https://y.qq.com/music_developer/assets/index-BjX5h1kl.js) says it does not currently accept individual developers and requests a business invitation. | The user declined outreach and chose the reference approach. Applicable provider and content permissions remain unverified. |
| NetEase Cloud Music | Its [official instructions](https://github.com/NetEase/skills/blob/master/netease-music-cli/SKILL.md) link an [individual developer application](https://developer.music.163.com/st/developer/apply/account?type=INDIVIDUAL). Its [licensing cooperation page](https://y.music.163.com/g/yida/f60e4d18c2284687934a7354dc0da4a9) offers a separate inquiry route. | The user chose the reference approach. The applicable service contract and permanent content rights remain unverified. |
| LRCLIB | Its [terms](https://lrclib.net/developers/terms) permit anonymous interface access and explicitly exclude third-party lyric rights. | Establish applicable rights for permanent tags, sidecars, backups and rebuilds. Interface registration does not grant those rights. |

The [LRCLIB interface reference](https://lrclib.net/docs.txt) says registration provides higher rate limits.
Its [served terms](https://lrclib.net/assets/TermsView-5d5e190f.js) say registration does not provide higher limits.
This conflict remains unresolved; do not rely on increased registered-client limits.
No credentials, sign-ins, registration, messages or private library data were used in these checks.
