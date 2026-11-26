# WAV intake plan

## Objective

Allow 16-bit and 24-bit little-endian PCM WAV sources through the existing scan and Lidarr intake paths. Keep source files read-only and retain the existing review, identity, approval and publication gates.

## Evidence

- `docs/PROPOSAL.md` records an observed WAV source with no conventional tags. It does not establish wider coverage.
- Synthetic local probe `/tmp/music-flow-wav-probe.xqD8Km1y/probe-valid-image.log` identified `wav` with `pcm_s16le` and `pcm_s24le`; pinned tools read empty, RIFF and ID3 tags, including ID3 artwork. Both PCM variants converted and decoded to AAC and MP3 without changing source hashes.
- The probe also identified `adpcm_ima_wav`; this plan does not claim support for that codec or other WAV variants.

## Review status

Independent review found that redelivery could clear legacy cleanup evidence or lose an earlier unsupported message. The follow-up reproduced and fixed both; a second review found no new high-priority issue. The integrated frozen candidate passed 70 targeted race tests, 163 parent and subtest results, with no skips, plus `go vet -p=1 ./...`; evidence is in `/tmp/music-flow-integrated-validation-XevRSo0U/report.md`. The earlier candidate also passed 67 focused race tests and 54 subtests without skips; that result predates the redelivery fix.

## Implementation and acceptance

- Trace every source-extension and input-format gate, identity check, receiver and discovery caller. Accept only verified WAV codecs; report unsupported WAV codecs visibly.
- Preserve empty tags and uncertain identity. Do not infer import completion or approval. Do not change existing profiles or output publication safeguards.
- Allow an explicit revision-bound retry of previously saved mapped WAV reports that were marked unsupported. Preserve unrelated reports and unresolved cleanup evidence.
- Exercise synthetic 16-bit and 24-bit source intake from scans and Lidarr, restarts, metadata/artwork reading, fingerprinting, explicit review, conversion, output validation and unchanged source bytes. Include real unsupported adaptive differential pulse-code modulation, 32-bit integer and floating-point WAV codec refusals and relevant source path safety checks.
- Use pinned local tools, offline nonroot containers and task-owned temporary data. Review and test combined changes before integration; document known limitations.
