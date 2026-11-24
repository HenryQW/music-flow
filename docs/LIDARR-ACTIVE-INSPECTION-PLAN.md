# Protect active Lidarr report inspection

## Goal

Keep an active report available until its private scan copy is cleaned up and any cleanup failure is recorded. This closes the dismissal race only. It does not provide durable crash recovery.

## Work

- Reproduce dismissal during a paused inspection and a subsequent cleanup failure with synthetic files.
- Admit one report inspection under the store lock after its revision check. Reject dismissal of that report until cleanup and failure recording finish. Release the admission on every return.
- Preserve redelivery and manual retry behavior; do not treat the admission as durable evidence.
- Test dismissal during successful and failing inspections, stale reports, cancellation and another independent report. Run relevant offline non-root tests and race checks.
- Obtain independent review of the combined change. Record validation and the remaining restart gap.

## Validation

- The dismissal regression failed before the guard and passed after it. The offline non-root Lidarr tests passed, including the race detector. The combined focused test and Go vet checks passed in `/tmp/music-flow-combined-final-check.log`.
- Independent review found no actionable issue in the combined output-audit and Lidarr changes. The complete suite remains unverified after its flow package timed out and reported three stale test failures. Their corrected cases pass in the combined focused check.
- The guard and any unpersisted cleanup-failure hold remain process-local. A crash, restart or database write failure still requires a durable recovery design.

## Safety boundary

Use synthetic input only. Do not alter source files, real media, deployment or live services. Preserve private staging on unexpected cleanup failure. Do not use the unfinished durable-recovery scratch candidate.
