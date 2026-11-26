# Scan Recovery Report Cursor Implementation Plan

> **For agentic workers:** Use superpowers:subagent-driven-development for this task. Preserve uncommitted work and use synthetic records.

**Goal:** Keep the held-report page position while a user reviews or acknowledges a report.

**Architecture:** Carry a validated signed report cursor through existing links, forms and redirects. Continue to bind acknowledgement to its saved preview and audit the exact evidence.

**Tech Stack:** Go, SQLite, Go templates and existing web tests.

**Spec:** `docs/PROPOSAL.md` and `docs/LIDARR-DURABLE-SCAN-PLAN.md`.

## Global Constraints

- Do not modify staging, source media, production state or unrelated user work.
- Reject repeated, empty and invalid cursor inputs before consuming a preview.
- Preserve signed identifiers, including zero and both int64 boundaries.
- Preserve the existing session, cross-origin and exact-byte audit checks.
- Use synthetic records and the pinned offline Linux image.

## Review Focus

- Page two: opening a report retains the signed report cursor.
- Successful acknowledgement: return to the same report page and preserve the audit.
- Failed acknowledgement: offer a link to the same report page.
- Invalid or repeated cursor: reject it before consuming the preview.
- Intent and report cursors: keep each independently and preserve existing intent behavior.

### Task 1: Retain report page position

**Files:** `internal/web/scan_recovery.go`, `internal/web/templates/scan_recovery.html`, `internal/web/scan_recovery_test.go` or a focused test file.

**Interfaces:** Continue to use `InvalidLidarrReportsPage` and the existing server-saved preview token. Keep report and intent cursors distinct.

- [x] Reproduce page-two loss with at least 101 synthetic reports and a signed zero cursor.
- [x] Carry validated cursors through report evidence, acknowledgement and refusal links.
- [x] Verify stale evidence refusal, unchanged audit behavior and invalid cursor handling.
- [x] Run focused web and scan recovery tests, then obtain independent review.

The integrated synthetic checks passed offline in `/tmp/music-flow-cursor-main.cABC6t1C/test.log`. Independent review found malformed query encoding could replace a preview; the fix and strengthened preview check passed follow-up review. Full combined validation remains pending.
