# Music Flow frontend

## Stack

Use Go's `html/template` for server rendering, Bootstrap for styled components, and htmx for partial-page updates. The user approved this stack. Do not add React, Tailwind, a Node build, or a separate frontend server.

Use Bootstrap **5.3.8** and htmx **4.0.0**, verified against their official stable release records. Serve their compiled assets locally and include their licence notices. Embed templates and static files in the Go binary. Keep the custom stylesheet small and readable; do not create another component system.

Use Bootstrap's `dist/css/bootstrap.min.css` and htmx's `dist/htmx.min.js`. Set `data-bs-theme="dark"` on `<html>` as a fixed colour mode; there is no theme switch. Before loading htmx, set `<meta name="htmx-config" content='{"includeIndicatorCSS":false,"mode":"same-origin"}'>`. Define request indicators in the local stylesheet. Do not use evaluation-dependent event attributes, trigger filters or JavaScript attribute values. Version 4 removed the old `allowEval`, `allowScriptTags` and `selfRequestsOnly` settings; do not copy them from version 2 examples.

Sources: [Bootstrap release](https://github.com/twbs/bootstrap/releases/tag/v5.3.8), [htmx release](https://github.com/bigskysoftware/htmx/releases/tag/v4.0.0), [htmx migration guide](https://four.htmx.org/docs/whats-new-in-htmx-4), [htmx configuration](https://four.htmx.org/reference/config/htmx-config).

## Visual direction

Minimal, modern and sleek. The direction adapts the user-supplied Linear design reference to a working tool: a near-black canvas, a charcoal surface ladder, hairline borders and one lavender accent. It is a dense application, not a marketing page. Music Flow keeps its own name and mark. Do not copy Linear logos, proprietary fonts or marketing layouts.

### Colour

| Token | Value | Use |
| --- | --- | --- |
| canvas | `#010102` | Page background, sidebar, sign-in |
| surface-1 | `#0f1011` | Workspace panel, fields, consent boxes |
| surface-2 | `#141516` | Panels, group headers, callouts |
| surface-3 | `#18191a` | Neutral buttons, current navigation, tags |
| hairline | `#23252a` | Dividers and panel borders |
| hairline-strong | `#34343a` | Field, button and consent borders |
| hairline-tertiary | `#3e3e44` | Hover borders |
| ink | `#f7f8f8` | Headings, track titles, field text |
| ink-muted | `#d0d6e0` | Body text |
| ink-subtle | `#8a8f98` | Secondary text, hints, paths |
| ink-tertiary | `#62666d` | Separators and decorative icons only |
| accent | `#5e6ad2` | Brand mark, primary button, field focus, changed-field marker |
| accent-text | `#828fff` | Links, focus outline, current-navigation icon, processing status |

Status icons use review `#f2c94c`, processing `#828fff`, queued `#8a8f98`, published `#27a644`, failed `#eb5757`, held `#f2994a` and skipped `#62666d`. A text label always states the status; colour is never the only signal.

- Use one chromatic accent. Do not add gradients, drop shadows or decorative colour. Surface steps and hairlines carry the hierarchy.
- Accent-coloured text uses `#828fff`: `#5e6ad2` text on the canvas is below 4.5:1.
- The reference hover fill `#828fff` gives white button text only 2.9:1. The primary hover keeps `#5e6ad2` and adds a 1-pixel `#828fff` inner ring.
- `ink-tertiary` measures 3.3:1 on the workspace. Do not use it for meaningful text.
- Use at most one primary button in each task area: Sign in, Scan for review, Approve and queue, Save settings. List actions are neutral buttons.

### Type, spacing and shape

- Use the system font stack (`system-ui, -apple-system, sans-serif`) and the system monospace font for paths and raw tag keys. Do not load remote or proprietary fonts.
- Body text is 14 pixels with 1.5 line height. Hints and captions are 12 pixels. Buttons are 13 pixels at weight 500. Page titles are 15 pixels and section titles 14 pixels, both at weight 600. The review track title is 22 pixels at weight 600 with -0.02em tracking.
- Fields use 14-pixel text, and 16 pixels on phones so that mobile browsers do not zoom on focus.
- Spacing uses a 4-pixel base: 4, 8, 12, 16, 24 and 32. List rows use 10-pixel vertical padding.
- Radii: 6 pixels for buttons and fields, 8 for callouts and group headers, 10 for panels, 12 for the workspace and sign-in card, and full pills for tags.

## Layout

- From 768 pixels: a 224-pixel canvas sidebar holds the mark, the **Jobs**, **Review** and **Settings** links, and Sign out at the bottom. The work area is one inset surface-1 panel with a hairline border, a 52-pixel top bar and content up to 1120 pixels wide.
- On phones: a top bar holds the mark and Sign out; the three links follow as equal tabs. Do not add a menu widget.
- Mark the current page with `aria-current`. The top bar shows the page title. Review detail shows a breadcrumb that ends with the source filename; a job's History page shows Jobs, then the filename, and marks Jobs as the current section. Jobs shows the worker state, which links to Settings.
- One footer line states that this is a milestone, not the full first release. Do not repeat milestone badges or introductions on each page.
- Components follow the workspace width through container queries. Narrow layouts stack; long titles and paths wrap.

## Components

- **Status:** a 16-pixel line icon plus a text label: Needs review, Queued, Processing, Published, Failed, Held or Skipped.
- **Job list:** group rows by state in decision order: Held, Failed, Needs review, Processing, Queued, Published, Skipped. A group header shows icon, label and count. One short note per group states its rule or consequence, instead of the same sentence in every row. A row shows the track title, artists, album and a quiet monospace source path. Failure and hold messages, the processing stage and a changed-source reason stay visible in the row. Owned output files follow the row text.
- **Lookup panel:** the first panel inside the review form for a track without a saved approval. It names iTunes as the only connected catalogue, lists the missing core fields, and offers a storefront select, a Search by select and one button: **Find metadata** (primary) before any lookup, then **Retry lookup** (secondary). Below it: a saved failure in the warning tone, a status line (count, storefront, search field, UTC time, cache bypass), a note that rank does not prove identity, and the candidates. Show eight candidates and put the rest in a disclosure.
- **Candidate row:** title and artist, then release, store position, duration and year, then text tags for title, artist and (when searching by album) album matches or differences, a warning tag for a duration difference above 10 seconds, the iTunes track and release identifiers and an Apple Music link. **Use this** is a neutral button; the chosen row gets an accent edge and a Chosen tag instead.
- **Chosen candidate:** a tinted block at the top of the Metadata panel with the release, album artist, storefront, identifiers, links, duration and incomplete-listing warnings, and the reminder that a digital release does not prove a physical edition.
- **Review comparison:** three columns: Field, Current source tags and Proposed for the listening copy. Labels are readable (Title, Artists, Album, Album artists, Disc, Track), never raw tag keys. On narrow screens each field stacks with visible Current and Proposed captions. A changed field gets a lavender edge and a Changed tag. A missing current value says Missing. Under each proposed value, a label names its source: iTunes (accent text), Imported, or Your edit (warning text); an edit that replaces an iTunes value also shows that value.
- **Consent:** each required checkbox sits in a bordered box beside the action that it authorizes.
- **Messages:** an error alert has a title, the readable message and a link to the field. A notice confirms a completed server action. Callouts give the review reason. Held work, a paused worker with queued work and a changed source use the warning tone.
- **History timeline:** one bordered list, oldest event first. Each event shows its status icon and label, a UTC time in monospace, and the message with line breaks kept. Profile, source version and output appear only where they differ from the previous event. A quiet "Attempt N" row starts each worker attempt. A job from before history recording shows a callout that earlier history is unavailable.
- **Sortable list:** a grip handle button at the far right of each row, shown only when the script has loaded, starts a drag with a mouse, pen or touch; `touch-action: none` on the handle keeps a touch drag from scrolling. There are no arrow buttons. The lifted row gets the surface-3 background and an accent ring and follows the pointer; the other rows slide aside. From the keyboard, Space or Enter on the handle picks up and drops, the up and down arrow keys move, and Escape or leaving the handle cancels; Escape also cancels a pointer drag. Visible instructions above the list explain this and describe each handle. A polite status line below the list announces pickup, each position, drop, cancellation and the save result. Without the script, a move form below the list (source, position, Move) replaces the handles.
- **Ghost button:** transparent, subtle text, surface-3 on hover. Use it for secondary row navigation such as History.
- **Disclosures:** native `<details>` hold secondary explanations only: scan limits, supported formats, approval scope and imported tags. Blocking warnings, required consent and the consequence of an action are always visible.
- **Icons:** small inline SVG line icons, 1.5-pixel stroke, hidden from assistive technology. No icon library.
- Do not give custom components Bootstrap class names that carry layout or styling, such as `row`, `nav` or `mark`.

## Pages

| Page | Content and actions |
| --- | --- |
| Jobs | Scan bar with the output profile, the required import-complete consent and Scan for review; scan limits sit in a disclosure. Real counts per state. Queued, active, review, failed, held, skipped and published states are distinct. Offer only valid actions: Review, Skip, Return to review, Cancel, Check and retry, Rebuild. Progress appears only when measurable. Initial import scanning must show the proposed work and output profile before one explicit approval. |
| Review | A list of tracks that wait for review. Detail: the track identity and source duration, why it needs review, the limits of the identity evidence, missing optional fields and imported tags, then the lookup panel before the comparison while no approval is saved. Show current and proposed metadata side by side, with changed fields highlighted. Allow the agreed candidate selection, existing-metadata approval, core corrections and skip actions. Explain every affected track when release-shared fields change. Tracks in other states are read-only and link to Jobs. |
| History | Track identity, current state, links to Jobs and Review, and the job's events with attempts. Every job row and review page links here, in every state. |
| Settings | Output profile, grouped by format and ordered by quality, and worker pause; source priority with drag, keyboard and no-script move controls and connection state (iTunes available on request, others not connected; with one connected source the order has no effect); storage paths with their access; integration status with entry requirements. Explain that changing provider settings does not retag published copies. Show whether secrets are configured, never their values. |

A small sign-in page sits outside these three work pages: a centred card with the mark, a password field and one primary button. There is one administrator, not an account-management interface. An empty library gets a clear explanation and next action, not demo data, fabricated counters or an empty chart.

## Interaction rules

- Keep application state on the server. htmx enhances ordinary links and forms; do not maintain a second client-side model.
- Make core actions work with normal page loads and form submissions. Return a full page for normal requests and the appropriate fragment for enhanced requests.
- Poll only while visible jobs are active. Stop unnecessary polling when work finishes. Do not add sockets or a background browser task system.
- Update status areas without replacing a form the user is editing. Keep keyboard focus stable: every control in the polled job list has a stable `id`, and the list contains no disclosure that a swap would close.
- A rebuild reuses approved metadata. A metadata refresh displays a comparison and does not apply it before approval.
- Show the consequence of identity replacement, correction carry-forward and external-file repair before approval. Do not make these choices silently.
- A lookup step saves the core fields, the identity note and the search controls as an unapproved draft, separate from the approved note. The search controls show the latest attempt; the candidate status line shows the search that returned the kept candidates. A candidate is chosen only when storefront, release and track all match the selection.
- Lookup and candidate choice are submit buttons inside the review form, with `formaction` and `formnovalidate`, so they send the current edits without approval checks and work without JavaScript. The duplicate-submission guard disables buttons only after the browser has built the request, so a named submit button keeps its value; a button with `data-busy` shows that text meanwhile. Each step redirects back to the review at `#lookup` or `#metadata`.
- Disable duplicate submissions while a request runs, but enforce duplicate handling on the server. Show success only after the server confirms it.
- Keep failed form values. Put a useful error next to the relevant field and provide an error summary when needed.
- Distinguish provider failure, no eligible match, an optional missing field and uncertain identity. Do not present all four as a generic failure.
- Animate reordering with the Web Animations API from each row's previous screen position (the FLIP technique), never by a transition on a row that jumps. Move a neighbour across the lifted row rather than the lifted row itself, so focus and pointer capture stay on its handle. Skip these animations when `prefers-reduced-motion: reduce` matches; the lifted row still follows the pointer.
- Reorder sources with Pointer Events, not desktop-only drag events. Each list item carries its hidden `order` field, so the form always submits the order on screen. An htmx request swaps in the saved list for success or a rejected order (400). For other errors and unreachable servers, keep the page, restore the saved order from the form's `data-saved` attribute and say that nothing was saved.

## Accessibility and security

Use native links, buttons, headings, labels and forms. Give every input a visible label. Repeated row buttons include the track title as visually hidden text. Links, buttons and checkboxes show a 2-pixel `#828fff` focus outline with a 2-pixel offset; fields show an accent border and ring. Keep sufficient text contrast. Use a small polite live region for job summaries, not the entire changing job list. Honor reduced-motion preferences; no decorative animation is needed.

Use Go's automatic escaping. Do not treat provider text as trusted markup. Protect state-changing requests against cross-site request forgery. Keep sessions protected and access private. Serve assets from this application; do not depend on a public asset host. Configure htmx without dynamic expression evaluation or injected inline styles, and use a restrictive content security policy. Bootstrap's data-image icons for selects and checkboxes are blocked by that policy: use native checkboxes with `accent-color` and a CSS-gradient select arrow.

## File layout

```text
cmd/music-flow/main.go          application entry point
internal/web/server.go         routes, forms, page responses and small presentation helpers
internal/web/assets.go         embedded templates and static files
internal/web/templates/        layout, pages, icons and small shared fragments
internal/web/static/app.css    application stylesheet with the tokens above
internal/web/static/vendor/    pinned Bootstrap and htmx assets and licences
```

Keep this as one small web package until real complexity justifies a split. Use Bootstrap classes directly in templates where they fit. Add Bootstrap's JavaScript only if a selected component needs it; navigation and ordinary forms do not.

## Acceptance

Check the real pages at phone and desktop widths, with keyboard navigation and with JavaScript disabled. Check sign-in, empty, active, review, validation, failure, hold and approval states. Do not add automated tests for CSS classes, static markup or Bootstrap/htmx behavior. Automated tests must protect core business decisions, authorization and data-loss boundaries. Report visual checks separately from automated tests.
