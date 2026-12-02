# Interface decisions for the overnight review

The goal was to reduce work between finding a track, correcting its metadata and approving it. Two reviewers traced the existing forms. An independent Opus High reviewer proposed alternatives and reviewed ten points against the product rules. The table records the final agreement.

| Decision | Options considered | Recommendation | Independent review and final choice | Cost if wrong |
| --- | --- | --- | --- | --- |
| Save before opening a specialist | Separate save and link, or save and open | Add an explicit primary-field save. | Also allow saving and opening one of the named specialist pages. Show other pending decisions before leaving. | An operator can lose edits when inspecting evidence. |
| Initial library evidence | Written evidence by exception, or evidence for every saved batch member | Keep the batch requirement. | Keep the batch note separate from individual approval. | A frozen batch can include a track whose evidence belongs to another decision. |
| Single-action confirmations | Checkbox and submit, or a named submit button | Use the named action for the same decision. | Require its exact value and keep independent attestations. | A generic submission could trigger an unintended change. |
| Active intake | Require a dry run, or recommend one with a separate activation action | Recommend a dry run. | Put the report link beside explicit activation. Keep the existing policy revision guard. | Activation could surprise an operator or an unnecessary gate could block a valid configuration. |
| External evidence | Preselect items the app observed, or leave evidence choices empty | Leave choices empty. | Observation alone cannot establish the operator’s attestation. | The app can record a claim the operator never made. |
| Batch selection | Automatic association, a page-wide wildcard, or visible eligible rows | Select visible eligible rows on request. | Submit each selected track and its revision. Preview that exact set. | An approval could include a hidden or changed track. |
| Navigation and versions | Return through Jobs, or link directly | Share landmarks and link exact versions. | Preserve the search term and cursor on return. Keep token-free receipts read-only. | Historical names or the search position can be lost. |
| Match and approval order | Always search first, always edit first, or use the track state | Put the next relevant action first. | Show search first for eligible unmatched tracks. Open secondary fields for a blocking identifier choice. | The user can miss a required decision or repeatedly scroll past irrelevant tools. |
| Pause and resume | Save all settings, or use a separate action | Limit the action to the worker setting. | Use the existing settings revision. Refuse a stale toggle. | An old form can restore an obsolete profile. |
| Position sorting and comparison | Sort unverified positions and compare sources, or defer | Defer both features. | Require an established use case and reliable position evidence first. | An incorrect sort can suggest the wrong edition order. |
