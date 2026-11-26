# WAV intake validation

The isolated copied checkout was tested with synthetic audio. The tested image was `music-flow-commit-check:local`, image ID `sha256:994de3b62ce7746d377393feeecd53a2f717cd24aa68fc16a2ce0736bdb1194c`. The image ran without network access, as user 10001, with a read-only root and checkout. No production media or provider was used. One initial, read-only image inspection ran without the requested task marker; it exited before the test runs. All test and vet containers used the read-only marker and task-specific command.

## Results

| Check | Result |
| --- | --- |
| New intake tests before the implementation | Failed: scan discovered zero WAV files, Lidarr marked WAV unsupported, and the refusal test saw unsupported extensions rather than codec errors. |
| `TestWAV` after the implementation | Passed: both PCM codecs via scan and Lidarr, explicit import confirmation and review, restart, output conversion, source hashes, metadata, artwork, offline fingerprint response, empty tags, unsupported codec and symlink refusal. |
| Selected discovery, Lidarr, approval and rebuild tests | Passed in the flow portion of `combined-exec.log`. The first receiver run failed because its test still assumed no WAV job. |
| Lidarr web configuration and receiver tests | Passed after correcting the test for WAV discovery. |
| `go vet -mod=readonly -p=1 ./internal/flow ./internal/web` | Passed with the corrected receiver test. |
| Saved unsupported WAV report after restart, before retry fix | Failed: revision-bound retry was unavailable for both supported and unsupported codec fixtures. |
| Saved-report retry and 32-bit PCM refusal regressions | Passed: mapped retry, stale revision, retained prior message and unknown fields, cleanup and retry holds, invalid mapping, unchanged source, and diagnostics for `pcm_s32le` and `pcm_f32le`. A separate restart check retained the exact scan intent and staged bytes while the hold blocked inspection. |
| Focused WAV, Lidarr retry, cleanup, mapping and web tests; Go vet | Passed after the retry fix. |
| Legacy unsupported-report redelivery | Two synthetic cases failed before the follow-up and passed afterward. Cleanup evidence remains held and the earlier unsupported message remains visible. A wider 55-test WAV and Lidarr selection passed; an independent follow-up review found no new high-priority issue. Logs: `/tmp/music-flow-wav-redelivery-tests.HYTm2y8n/`. |

Run logs are in `/tmp/music-flow-wav-intake-tests.tXsFTFaK/`: `red.log`, `combined-exec.log`, `web-vet.log`, and `wav-final.log`. The pinned-tool capability probe is `/tmp/music-flow-wav-probe.xqD8Km1y/probe-valid-image.log`. The probe and tests do not establish production readiness, real Lidarr delivery, player compatibility, or support for other WAV codecs or tag forms.

## Reproduction in this environment

The following exact command runs the current WAV tests. The read-only script checks the read-only task marker, builds the test binary with the offline module cache, and runs `^TestWAV` with a four-minute Go test timeout. The host command was bounded to 300 seconds. The work directory is private to this task. The executable temporary mount is needed for existing test helper scripts.

```sh
docker run --rm --pull never --network none --user 10001:10001 --read-only --cpus 2 --memory 3g --pids-limit 128 --tmpfs /tmp:rw,exec,mode=1777 --mount type=bind,src=/private/tmp/music-flow-wav-intake.ORbRFbWf/checkout,dst=/checkout,readonly --mount type=bind,src=/Users/henry/go/pkg/mod,dst=/cache/pkg/mod,readonly --mount type=bind,src=/tmp/music-flow-wav-intake-tests.tXsFTFaK/marker,dst=/task-marker,readonly --mount type=bind,src=/tmp/music-flow-wav-intake-tests.tXsFTFaK/wav.sh,dst=/task-wav.sh,readonly --mount type=bind,src=/tmp/music-flow-wav-intake-tests.tXsFTFaK/work,dst=/work --workdir /checkout --entrypoint /bin/sh music-flow-commit-check:local /task-wav.sh
```

The selected flow test expression and web checks are in `test.sh` and `web-vet.sh` in that same temporary directory. The red log used the original narrower intake tests before the four implementation gates changed. For the review follow-up, replace every occurrence of `wav.sh` in the command above with `review-tests.sh` for the narrow regression, or `review-final.sh` for the combined checks. The logs are `review-red.log`, `review-green.log` and `review-final.log`. Use `hold.sh` for the later scan-intent regression; its result is in `hold.log`. The final vet run is in `review-vet.log`. The red run also exposed a mistaken initial expectation that a codec refusal makes Scan return no error; that test expectation was corrected. These files are session evidence, not durable test dependencies.
