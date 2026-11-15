# Chinese script conversion: entry checks

The required conversion remains unimplemented. [PROPOSAL.md](PROPOSAL.md) keeps the product rules.
A storefront, shared Han character or lyric language does not establish the language of an exact title or name.
Preserve Japanese, mixed-language and uncertain text. Keep original provider text as evidence.

## Candidate assessment

| Candidate | Verified evidence | Decision and limit |
| --- | --- | --- |
| `github.com/longbridgeapp/opencc` `v0.3.13` | Its [module](https://raw.githubusercontent.com/longbridge/opencc/v0.3.13/go.mod) depends on `github.com/liuzl/da`, which [imports Cedar](https://raw.githubusercontent.com/liuzl/da/14771aad5b1d/api.go). The pinned [Cedar licence](https://raw.githubusercontent.com/liuzl/cedar-go/80a9c64b256d/LICENSE.md) contains GNU General Public License version 2 text. | Do not add it before reviewing the complete licence position. The converter itself has not been executed here. |
| Debian OpenCC, Open Chinese Convert, `1.1.6+ds1-1` | [Debian](https://packages.debian.org/bookworm/opencc) lists a native executable and its runtime dependencies. The [OpenCC package copyright](https://metadata.ftp-master.debian.org/changelogs/main/o/opencc/opencc_1.1.6+ds1-1_copyright) identifies Apache License 2.0 for OpenCC and its Debian packaging. | Candidate for a separately verified native-tool integration. Transitive notices and image distribution obligations remain open. |

The native executable can fit the existing one-application, one-image design.
Its [Traditional-to-Simplified configuration](https://raw.githubusercontent.com/BYVoid/OpenCC/ver.1.1.6/data/config/t2s.json) selects phrase and character dictionaries.
Its [command source](https://raw.githubusercontent.com/BYVoid/OpenCC/ver.1.1.6/src/tools/CommandLine.cpp) catches conversion exceptions, writes diagnostics and returns zero.
Do not treat exit status alone as successful conversion. Test diagnostics and output before any integration.

A read-only local probe found no `opencc` executable in `music-flow-check:dev`, `music-flow-tools:dev` or `music-flow:milestone`.
The check image's local Debian package cache contained no package archives.
No OpenCC package was installed, no native conversion ran and no music provider was contacted.
Runtime behavior, local offline package availability beyond these probes, exact dictionary behavior and image compatibility remain unverified.

## Safety boundary for any later implementation

| Boundary | Required behavior |
| --- | --- |
| Language | Require independent evidence for each exact field. Country or shared characters alone are insufficient. |
| Original credit | Keep original provider text and credit evidence unchanged. Do not invent translations or change names without field-specific eligibility. |
| Conversion | Show exact original and proposed text. Fail closed on invalid input, tool diagnostics or invalid output. |
| Consent | Keep language, conversion, recording, edition, identifiers and processing consent separate. |
| Rebuild | Reuse the approved snapshot. Do not silently reconvert after a tool or dictionary update. |
| Files | Never pass source media or original metadata as an output file. Preserve filenames and approved output until validated replacement. |

A bounded synthetic tool probe needs the executable, configuration and compiled dictionaries in an isolated environment.
Check phrase handling, exact whitespace, invalid input, missing configuration and diagnostics before selecting an integration.
Representative real editions, assistive technology, players and production acceptance remain separate gates.
