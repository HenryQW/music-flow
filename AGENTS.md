# Music Flow

Read [PROPOSAL.md](docs/PROPOSAL.md) for product rules, [GLOSSARY.md](docs/GLOSSARY.md) for domain terms, and [DESIGN.md](docs/DESIGN.md) for the frontend. [MILESTONES.md](docs/MILESTONES.md) records delivered scope and gaps; [OPERATIONS.md](docs/OPERATIONS.md) holds build, run and recovery guidance.

## Scope and architecture

- This repository owns the service, tests, documentation, root `Dockerfile` and `.dockerignore`.
- `Server-Configs` owns deployment configuration only. Do not change that repository or live services during implementation here.
- Build one Go application and one Docker image. Use the standard library before adding dependencies.
- Use Go templates, Bootstrap for styled components, and htmx for partial-page updates. No separate frontend server or Node build.
- Use SQLite for durable state and jobs. Package the required audio tools in the image; do not depend on host binaries.
- Keep implementation small. Do not add a plugin system, generic workflow engine, distributed queue or speculative abstractions.

## Safety and product rules

- Never alter source or seeding files. Work with synthetic samples and private staging until live testing is authorized.
- Keep release groups, editions, recordings and release tracks distinct. Uncertain identity requires review.
- Preserve approved metadata and manual corrections during rebuilds. Provider refresh requires a preview and approval.
- Publish only validated output. Preserve unrelated files and externally edited output; recover interrupted replacement jobs safely.
- Validate untrusted requests, paths, media and provider data at their boundaries. Keep authentication and meaningful errors.
- Never commit credentials, runtime databases, real media, local context notes or the legacy source export.
- Pin dependency, asset and tool versions. Verify native interfaces before writing integrations; do not invent provider behavior.
- Provider failures and unverified capabilities must be visible. An incomplete milestone is not a production-ready release.

## Tests and checks

- Test core business behavior only: identity and field eligibility, priority, persistent corrections/skips, refresh approval, job recovery and safe publication.
- Include security and data-loss cases that protect those operations. Use the smallest runnable regression for a real risk.
- Do not test static configuration, framework behavior, getters, trivial wiring, visual class names or every function separately.
- Use Go's test tools and temporary files. Do not add a testing framework, coverage quota or large fixture collection.
- Verify audio integrity and the container with bounded integration probes. Never use production files as writable fixtures.
- Report the exact checks run and remaining gaps. Keep noisy output in temporary logs and show bounded summaries.

## Delivery

- Keep useful instructions in this repository, not only in session notes. Keep build and run instructions current.
- Record plans, milestones, evidence and detailed guidance in `docs/`. Keep `README.md` a short introduction with links, not a progress journal.
- No image publication, deployment, production migration or automatic merge without separate authorization.
