# Artwork reference plan

Status: IN PROGRESS (2026-11-27). Henry chose to move embedded artwork out of job records.

## Problem

`Metadata.Artwork` holds the embedded cover as base64 inside every saved job body,
approval snapshot and preview. On the NAS trial database, 27 of 128 jobs exceed the
512 KiB record limit (`MaxInitialRecordBytes`). The largest job is 1,025,275 bytes, and its
artwork is 1,019,364 bytes. QQ Music search, bulk initial approval and the dry-run
refuse these jobs.

## Fact that sets the design

Artwork has one origin: `readMetadata` reads the first embedded image from the source
file (`internal/flow/media.go`). No provider or review step changes it. The source is
bound to the job by `SourceHash`.

## Design

- `Metadata` saves `ArtworkSHA256` (hex) and `ArtworkBytes` instead of the image bytes.
  The image bytes are not saved in SQLite.
- The scan reads the image, checks the existing 2 MiB limit and saves the hash and size.
- The renderer reads the image again from the source. It refuses publication with a
  hold when the image hash differs from the approved hash. It then compares the
  read-back output image hash with the approved hash.
- Review compares hashes to show "Changed". Missing artwork means `ArtworkBytes == 0`.
- No separate artwork table: the source file already holds the bytes, so a copy would
  need its own cleanup and integrity rules for no gain.

## Old records

The only database with old records is the NAS trial database created on 2026-11-26.
It holds 128 jobs in Review and no approvals, previews or journals. There is no
compatibility reader: old `Artwork` fields fail the strict decoder visibly. The trial
database is reset and rescanned at the next NAS trial deployment, after Henry agrees.

## Acceptance

- A saved job with embedded artwork is a few KiB, not hundreds.
- Publication writes the source image unchanged, and read-back verification passes.
- A source image changed after approval holds publication.
- Focused flow tests, web tests, vet and the full suite pass.
