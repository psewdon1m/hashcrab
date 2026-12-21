# Part I. Interface And Interaction Unification

> This is a normative component of the [System Unification Specification](./UNIFICATION_SPECIFICATION.md).

The key words **MUST**, **MUST NOT**, **SHOULD**, **SHOULD NOT** and **MAY** are
normative. Numeric defaults may change only after workload measurement, while
the safety property behind every limit MUST be preserved.

## Mandatory Material-Divergence Protocol

During implementation, compare this guide with the behavior that already
exists in the target project. A difference is **material** when it changes
observable behavior, UI or UX, accessibility, a data or API contract,
persistence, security or trust boundaries, limits, deployment, update or
recovery behavior, compatibility, or operator workflow.

When a material difference is found, the implementer MUST NOT silently replace
the existing behavior or silently depart from this guide. The implementer MUST:

1. pause the affected decision while continuing only independent work that
   cannot prejudice the decision;
2. notify the operator before implementing the divergent behavior;
3. provide a material-divergence report containing:
   - the applicable rule and document section;
   - the observed project behavior with file, configuration or runtime evidence;
   - the exact difference and why it is material;
   - effects on users, data, security, operations, compatibility and rollback;
   - viable options, including preserving the project, adopting this guide, or
     using a staged compatibility path;
   - a recommended option and the verification required for each option;
4. ask the operator explicitly which option to apply;
5. record the decision and its rationale before resuming the affected work.

Silence is not approval. If the difference exposes an immediate security or
data-loss risk, report it as urgent and avoid destructive action; make only
previously authorized, reversible containment changes until the operator
decides.

---
## 1. Product Character

An operational interface is a tool, not a marketing page. It should be quiet,
technical, dense and optimized for repeated work. Content appears immediately;
decorative hero sections, floating cards, gradients, glass effects, textures
and ornamental shapes are outside this visual language.

The unified style is based on:

- a true black working surface;
- white information and structural lines;
- one configurable blue or cyan accent;
- monospaced typography;
- rectangular geometry;
- hierarchy expressed through line opacity, spacing and position rather than
  shadows or nested decorative containers.

## 2. Theme, Typography And Geometry

### 2.1 Theme Inputs

The complete ordinary theme is derived from exactly three user-configurable
colors:

| Token role | Baseline | Purpose |
| --- | --- | --- |
| Dark | `#000000` | Page, panel, control and dialog background |
| Light | `#ffffff` | Primary text and strongest outlines |
| Accent | `#00a8ff` | Active state, headings, focus and live emphasis |

All three colors MUST be editable under Appearance settings. A reset action
restores the baseline. Changes apply consistently to the login page and every
authenticated view.

Structural colors are derived from the light color:

```css
--line-inner: color-mix(in srgb, var(--light) 50%, transparent);
--line-middle: color-mix(in srgb, var(--light) 75%, transparent);
--line-outer: var(--light);
--surface-raised: #050505;
--surface-code: #0b0b0b;
--text-muted: #9a9a9a;
```

Semantic colors are exceptions and are used sparingly:

- danger or error: `#ff4d4d`;
- success or healthy: `#2dff9a`;
- information: the configured accent.

All primary borders are normally `1px`. Outer, middle and inner boundaries use
100%, 75% and 50% light opacity respectively. Do not make every nested outline
equally strong.

### 2.2 Typography

Use a stable monospace stack:

```css
font-family: Consolas, "Cascadia Mono", "Segoe UI Mono", monospace;
letter-spacing: 0;
```

- Page titles are uppercase, accent-colored, approximately `22px` and
  left-aligned.
- Compact panel headings are `13-15px`.
- Body and metadata text are normally `12-14px`.
- Muted explanatory text uses a line height between `1.5` and `1.7`.
- Button labels begin with a capital letter.
- Ordinary content MUST NOT use negative letter spacing or unbounded
  viewport-width font scaling.
- A login wordmark MAY use a bounded `clamp()` chosen from the actual character
  count so it never overflows the panel.

Description text may step down at explicit character thresholds. Its vertical
origin remains fixed, so editing never moves the first line.

### 2.3 Geometry And Spacing

- Corners are square by default. Radius is `0` and MUST NOT exceed `8px` when a
  platform convention requires rounding.
- Base control height is `34-38px`.
- Standard padding values are `8px`, `12px` and `18px`.
- Standard gaps are `8px`, `12px`, `14px` and `18px`.
- The outer viewport inset is approximately `18-24px`.
- Stable controls and status changes MUST NOT reflow neighboring content.
- A bordered workspace may contain structured sections, but decorative cards
  MUST NOT be nested recursively.

## 3. Shared Interaction Contract

### 3.1 Hover, Focus, Pressed And Disabled States

Buttons, clickable rows, inputs, selects and interactive work items share one
state language.

On hover and keyboard focus:

1. Text and outline become the accent color.
2. The background becomes a 10% lighter mix of the dark surface.
3. The transition lasts about `160ms`.
4. The element grows through `transform`, never through layout dimensions.

Growth adds the same absolute number of pixels to both dimensions:

```js
const growth = Math.min(width, height) * 0.05;
const scaleX = (width + growth) / width;
const scaleY = (height + growth) / height;
```

Items touching a grid edge set `transform-origin` to that edge so growth moves
inward. Growth MUST NOT overlap unrelated controls.

Pointer press scales to approximately `0.985` for about `60ms`. Keyboard focus
also receives a visible `1px` accent outline with a `2px` offset, except where
the input border itself is the complete focus indicator.

Disabled or pending controls preserve their dimensions, use `0.45` opacity and
do not scale. A long-running command replaces its verb with a progressive label
such as `Saving...` or `Checking...`.

### 3.2 Drag And Drop

Use direct manipulation only where order has semantic or personal meaning.

During a drag:

1. Source opacity becomes approximately `45%`.
2. The pointer is compared continuously with the target midpoint.
3. A `1px` accent insertion line shows the exact destination.
4. Drop updates the order immediately.
5. Browser-local order is persisted locally; server-visible order is persisted
   through the API and audited.

Dragging MUST suppress the item's ordinary open or navigation action.

### 3.3 Overlays

Focused forms, destructive confirmation, imports and restore actions use a
custom overlay:

- a fixed full-viewport backdrop;
- `rgba(0,0,0,.35)` plus about `9px` backdrop blur;
- a dialog centered on every open;
- maximum dimensions constrained to the viewport with internal scrolling;
- header dragging clamped to an `8px` viewport inset;
- backdrop click and explicit close control;
- no accidental close from a click inside the dialog.

Notifications render above overlays; overlays render above workspaces.

## 4. Authentication And Primary Navigation

### 4.1 Login View

- The view occupies at least `100vh` and centers a panel with CSS Grid.
- Viewport padding is `24px`; panel width is `min(560px, 100%)`.
- The panel uses one outer border, no radius, no shadow and no decorative
  divider between wordmark and form.
- The wordmark is uppercase, accent-colored and distributed across the
  available width. It remains a single accessible heading even if glyphs are
  individually laid out.
- Availability is shown by text and color. Healthy and unavailable states use
  distinct words; motion is never the only signal.
- Availability is checked immediately and periodically. A valid
  authentication rejection does not mean the service is unavailable.
- The form is one column with accessible login and password labels, correct
  autocomplete attributes and client-side validation for empty fields.
- Pressing Enter submits exactly the same pending-safe action as the button.
- A failed attempt keeps the form visible and places focus where correction is
  possible.

Authentication, identity verification, recovery, provisioning and settings
forms MUST render every login, username, email, password, PIN, recovery-code
and access-token input empty on first open. Reopening or resetting such a form
MUST clear those values again. The application MUST NOT prefill `admin`, an
example account, a deployment credential or any previously submitted value
through HTML attributes, client-side initialization, server-rendered state,
local storage or query parameters. A placeholder is descriptive UI text, not a
field value, and MUST NOT contain a real credential. Standards-based
`autocomplete` attributes remain required so an operator may explicitly use a
browser or operating-system credential manager; application code must not
simulate that behavior with defaults.

### 4.2 Sidebar

The desktop sidebar is fixed at `242px` width. In auto-hide mode it is fully
translated left while an invisible `18px` activation strip remains. Hovering
the strip or menu reveals it in about `180ms`; leaving hides it.

In fixed mode, content receives `266px` left padding: menu width plus content
gap. At `720px` and below, fixed mode MUST give way to an explicit menu button
instead of permanently consuming the narrow viewport.

Primary destinations may be reordered and persisted. Documentation and logout
form a fixed bottom group and are not draggable. The active destination uses
accent text, border and an external left marker. Navigation changes views
without a full page reload.

The active destination name appears once at the upper left of content. Do not
duplicate it inside the first panel.

## 5. Workspaces, Feedback And Documentation

### 5.1 Workspaces

A detail view uses one fullscreen work surface with:

- an uppercase title at the upper left;
- a close control at the upper right;
- description and structured fields first;
- related collections below when the domain requires them.

Close returns exactly one navigation level. Shared field definitions are
references: editing one updates every placement, while placement order can
remain local to each collection.

Dashboard metrics use stable grids and may be reordered. Graph workspaces use
all available space; presentation controls start collapsed. Domain entities
and field metadata need visibly distinct styling without adding arbitrary
theme colors.

### 5.2 Confirmation And Notices

Deletion, revocation, deny-listing and restore operations require a custom
confirmation that states:

- which resource is affected;
- whether the effect is local or global;
- what remains installed or stored elsewhere;
- whether identity data is revoked or denied;
- whether and how the operation can be reversed.

Native browser `confirm()` and `alert()` are not acceptable finished UI.

The notice stack is fixed `18px` from the top and right, with width
`min(410px, calc(100vw - 36px))`. Show at most five notices. Success,
information and error use their semantic borders and explicit text. Success and
information may dismiss after `4.5s`; errors remain about `8s`. Every accepted
mutation shows pending feedback and a final outcome.

### 5.3 Settings Information Architecture

Settings is a primary destination with full-width sections for:

1. Appearance.
2. Security.
3. Backup and recovery.
4. Logging and audit.
5. Release and update status when local updates are supported.

Each section contains small named groups. Security, persistence and external
behavior controls include a concise consequence or recovery hint.

### 5.4 Search

Search is a rectangular toolbar unit, not a floating rounded box. Filtering is
immediate, case-insensitive and client-side when the complete bounded dataset
is already loaded. It matches the visible label plus stable identifiers and
descriptive metadata appropriate to that view. Search does not create audit
events or success notices.

An empty query restores the current list. No-match state remains muted and
does not hide the create action.

The search field belongs to the collection command bar defined in section 6.
It MUST NOT scroll away while the collection below it continues scrolling.

### 5.5 Documentation View

Documentation is a normal application view, not a modal. On desktop it uses a
left navigation column of about `220px` and a flexible article column. The
navigation is sticky and begins with immediate search over headings and body
text.

The article column uses `24px 32px 64px` padding, restrained heading sizes,
bordered code blocks, collapsed-border tables and accent-left notes. At about
`1000px`, documentation navigation stacks above content and article padding
reduces to `20px`.

Services may change article content and domain examples, but not the shared
layout, search behavior, typography hierarchy or responsive contract.

## 6. Sticky Collection Command Bars

Any page or menu that filters, creates, summarizes or changes a collection has
one command bar immediately above that collection. Search MUST NOT be rendered
as a list item, placed below the first records or separated from related
commands by an unrelated panel.

### 6.1 Content And Order

When present, controls appear in this left-to-right order:

1. Search or filter input.
2. Collection information, such as item count, active revision, checksum,
   selection count or synchronization state.
3. Primary collection action, normally create or add.
4. Secondary collection actions, such as history, import, export or bulk edit.

Search, information and actions share one horizontal line and one visual
height. Do not put a create button at the bottom of a long list when it is a
page-level action. Row-specific actions remain inside their own rows.

If several metrics are required, combine them inside one information unit
rather than turning each number into a separate card. The most important
primary action stays visible without opening an overflow menu.

### 6.2 Reference Geometry

The proven desktop geometry is:

```css
.collection-command-bar {
  display: grid;
  grid-template-columns:
    minmax(240px, 1fr)
    minmax(250px, auto)
    auto
    auto;
  align-items: stretch;
  gap: 12px;
}

.collection-search,
.collection-information {
  min-width: 0;
  border: 1px solid var(--line-middle);
  padding: 10px 12px;
}

.collection-list {
  margin-top: 14px;
}
```

The search unit is a two-column grid: a short uppercase or title-case prefix
and `minmax(0, 1fr)` input separated by `12px`. The inner input has no second
border; the toolbar unit provides the boundary. Base controls remain at least
`36px` high.

If the information unit has a primary value and subordinate digest or count,
use two columns with `4px 14px` gaps and let the subordinate line span both
columns. The primary value uses the accent color; labels and secondary values
are muted.

### 6.3 Sticky Behavior

The command bar is attached to the top of the list's scrolling context:

```css
.collection-command-bar {
  position: sticky;
  top: var(--collection-sticky-offset, 0px);
  z-index: 20;
  background: var(--dark);
}
```

- The sticky offset equals the height of any persistent application header
  inside the same scrolling container. Do not guess a viewport offset when an
  ancestor is the actual scroll owner.
- The bar remains visible from the first row to the final row.
- Its opaque background prevents list text from showing through.
- Add bottom padding or the existing `14px` list gap so content never touches
  the bar while scrolling.
- Sticky behavior MUST be tested inside the real overflow ancestor. An
  ancestor with an accidental `overflow: hidden`, transform or insufficient
  height can silently break it.
- Focus, autocomplete and dropdown menus from the bar render above list rows
  but below global dialogs and notices.
- Filtering preserves scroll only when the current position remains valid;
  otherwise return the list to its first result.

On ordinary desktop and tablet widths the units stay on one line. At a width
where the four minimum columns cannot fit, a product may enter an explicit
mobile mode: hide non-essential secondary metadata, shorten secondary actions
to accessible icon buttons, or wrap the complete bar into two controlled rows.
The bar remains one sticky unit, search stays first and the primary action
never moves below the collection.

### 6.4 Behavioral Rules

- Filtering is immediate for a bounded local dataset; remote filtering is
  debounced, cancellable and announces loading and result count.
- The count describes the filtered set and, when useful, also the total, for
  example `18 of 240`.
- Clearing search restores the canonical order.
- Reordering is disabled while a filter changes the visible order unless the
  product defines an unambiguous filtered-reorder contract.
- Search input does not create audit events. Create, import, bulk edit and
  order persistence do.
- Empty and error states render below the command bar, so recovery controls
  remain available.
- The bar receives a semantic search landmark or toolbar label, and every
  control remains keyboard reachable.

## 7. Embedded Node-Canvas Editors

A node canvas is appropriate when spatial relationships, directional links,
ordered processing or containment communicate more than a table can. It is
not a replacement for an ordinary form, list or dependency report.

The reference architecture is a reusable node-editor framework embedded by a
host application in a restricted visual-only profile. The host owns identity,
authorization, persistence, revision history and notifications. The editor
owns world-coordinate interaction, graph editing and serialization.

### 7.1 Layered Architecture

Keep these boundaries separate:

| Layer | Responsibility |
| --- | --- |
| Project model | Versioned schema, stable IDs, geometry, membership, connections and annotations |
| Command/history layer | Atomic mutations, undo/redo, copy/paste, duplicate and delete |
| Type and node registry | Allowed node definitions, parameters, ports and compatibility |
| Canvas UI | Rendering, selection, pan/zoom, drag, resize, library, inspector and overlays |
| Embed adapter | Mount/destroy lifecycle, mode, theme tokens and host callbacks |
| Host application | Authentication, API loading/saving, checksums, revisions, restore and audit |
| Optional runtime | Scheduling, execution, assets, timeline and telemetry only when the product executes graphs |

The saved project remains data, never serialized DOM. At minimum it contains
format and schema versions, metadata, settings, viewport, background, nodes,
containers, groups, connections and annotations. Optional presets and assets
are included only when enabled. Every reference uses a stable ID rather than a
screen label or array index.

### 7.2 What To Keep And What To Remove

For a visual architecture or topology editor, retain:

- world-coordinate pan, cursor-anchored zoom, fit-all, fit-selection and return
  to origin;
- an optional hierarchical grid and snapping for nodes, containers and groups;
- selection, marquee selection, multi-element movement, resize and keyboard
  editing shortcuts;
- a library containing only allowed domain node types, empty containers and
  approved presets;
- typed or decorative connections, explicit routing and arrow direction when
  relationships need them;
- containers for visible ordered membership and groups for loose spatial
  organization;
- text and geometric annotations;
- inspector, context menu, minimap and visibility toggles when they support the
  actual use case;
- schema validation, unresolved-node handling, canonical serialization and
  viewport culling;
- host callbacks for save, project-change reason and lifecycle cleanup.

Remove or disable in a visual-only embedding:

- run, stop, queue, execution status and backend selection;
- scheduler, worker, GPU and host-execution adapters;
- timeline, frame controls and streaming/backpressure settings;
- resource telemetry and runtime dashboards;
- generic executable node packs that are outside the host domain;
- asset import and media preview when the map does not use media;
- standalone multi-project tabs, filesystem open/save and export UI when the
  host API owns one authoritative project;
- machine-control APIs, plugin installation and any path that executes dynamic
  code.

If the shared schema requires optional execution or timeline fields, keep
inert validated defaults in serialized data while removing their UI and runtime
side effects. Do not create a divergent private schema merely to hide controls.

### 7.3 Embedding Contract

The host initializes the editor only after loading and validating the project.
It supplies:

- `embedded-edit` or `embedded-readonly` mode;
- `visual-only` capability when execution is forbidden;
- an allow-list of domain node definitions;
- whether the framework's generic node library is registered;
- theme tokens compatible with the host shell;
- save and project-change callbacks.

The reference visual profile registers one descriptive text-node family,
disables the generic node pack and enables visual-only mode. A registry may
still require a no-op implementation for structural validation; the editor
MUST make it unreachable because UI hiding alone is not an authorization
boundary.

Mount and destroy are paired. Destroy cancels listeners, observers, telemetry,
animation and pending work. Recreating an editor without cleanup is a memory
and input-handler leak.

### 7.4 Canvas Navigation And Editing

- Wheel zoom is anchored under the pointer and clamped. The demonstrated
  editor uses a broad `0.05` to `8` range.
- Hold Space and drag, or use the middle button, to pan.
- Fit commands use all visible graph bounds plus approximately `96px` padding.
- Origin returns the viewport center to world origin without changing domain
  data.
- Double-clicking empty canvas may open the library at the pointer. A keyboard
  shortcut offers the same action.
- Marquee drag selects. Shift adds or removes items. Dragging any selected item
  moves the selection as one transaction.
- Copy, cut, paste, duplicate, delete, bypass and undo/redo operate through the
  command layer, so internal connections and history remain consistent.
- Interactive fields stop pointer propagation; editing text must not begin a
  node drag.
- Right-click opens an element or connection menu at the pointer. Menus are
  clamped to the viewport and close after a command.
- Off-screen top-level elements are culled with a roughly `300px` screen-space
  safety margin. Selected and actively dragged elements are never culled.

Viewport movement is presentation state but may still be persisted so the map
reopens where the operator left it. It should use a slower save debounce than
structural edits.

### 7.5 Nodes, Containers, Groups And Connections

A node contains stable type ID and version, position, size, label, parameters,
ports, visual state and optional parent IDs. Rendering resolves its definition
from the registry. Unknown definitions remain visible as unresolved nodes with
their raw state preserved; never discard data merely because a plugin is
temporarily absent.

A container owns an ordered list of node IDs and aggregate input/output ports.
An embedded Open Node host MUST make every supported node definition that it
exposes in its library movable into a Container and back to the top level.
Containment changes layout, ordering and boundary routing; it MUST NOT reduce
the node's represented information or functional capability. The contained
renderer MUST preserve:

- a recognizable version of the node's visual identity, hierarchy, color and
  state;
- the primary content, values, validation state and meaningful port context;
- every operator action and editable control available on the full node,
  including file Open, Download and Upload/Replace actions where applicable;
- attached assets and all serialized node state without conversion or loss.

A compact layout MAY reflow controls or expose them through an explicit
contained-node expansion affordance, but it MUST keep them reachable without
temporarily removing the node from the Container. Replacing the real contained
view with a generic parameter summary is not conformant when that hides visual
or functional behavior. Moving a node into a Container, saving, reloading and
moving it back out MUST be a lossless round trip. An unresolved third-party
definition may remain visibly unresolved and non-insertable, but it is not a
supported library node for purposes of this requirement.

Dropping a compatible top-level node into it:

1. verifies the node definition declares container compatibility;
2. calculates insertion position from the pointer and visible slot midpoint;
3. removes the node from a spatial group;
4. sets the parent-container reference and inserts the ID once;
5. removes computational connections that cannot remain valid through the
   container boundary while preserving decorative relationships;
6. records the operation as one undoable transaction.

Because removing connections can lose semantic information, a general-purpose
editor SHOULD preview or confirm that effect when more than trivial visual
links are attached.

Contained nodes are displayed in a fixed-height compact card and can be
reordered with a live insertion line. The container's port positions track the
first and last visible slots. Collapsing a container hides its list but retains
membership and order.

A group is spatial rather than sequential. Membership is recalculated from
complete containment; when groups overlap, the smallest containing group wins.
Contained nodes are excluded because their container is the top-level spatial
member. Moving a group moves its current members together.

Connections store endpoints by element and port ID. Decorative connections use
normalized anchors so resizing preserves attachment. Computational connections
validate direction, kind, multiplicity and type compatibility before commit.

### 7.6 Proportional Compact-Node Geometry

Changing a node from top-level rendering to a contained preview MUST preserve
the proportion devoted to its primary content. Do not blindly apply the normal
three-column `inputs / parameters / outputs` layout to a text-dominant node.

The demonstrated geometry is:

- top-level text node: `360px` outer width and `30px` horizontal body inset,
  leaving about 83% for text;
- default container: `280px` outer width with `9px` list padding;
- contained card: approximately `262px` outer width;
- compact text body: one flexible column with `22px` horizontal inset, again
  leaving about 83% for text.

The portable rule is:

```text
content_ratio = editable_content_width / node_card_width
abs(compact_ratio - full_ratio) <= allowed_tolerance
```

Use a tolerance no larger than `0.12` in a geometry test. The field must then
scale continuously when the container is resized.

```css
.compact-node.is-text .compact-node-body {
  grid-template-columns: minmax(0, 1fr);
  padding-inline: 22px;
}

.compact-node.is-text .port-summary {
  display: none;
}

.compact-node.is-text .primary-parameter {
  width: 100%;
}
```

Hiding repeated per-node port labels is appropriate when the container already
represents sequential input/output and the text field is the dominant content.
For a node whose ports carry essential meaning, place compact port indicators
as non-sizing overlays or reserve a proportional, bounded inset; never let two
fixed side columns consume most of a narrowing card.

### 7.7 Persistence, Revisions And Concurrency

The host loads one canonical project, displays revision and checksum metadata,
and listens for change reasons. Structural changes may save after roughly one
second of inactivity; viewport-only changes use a longer debounce.

Only one save runs at a time. If another change occurs during the request, set
a queued flag and serialize the newest complete project after the active save
finishes. This prevents an older response from overwriting a newer edit.

Each accepted save creates an immutable revision with actor, reason, timestamp
and content checksum. Restore creates a new revision from a selected source; it
does not move the active pointer backward or erase later history. The UI shows
`Modified`, `Saving`, `Saved` and `Save failed` explicitly.

For multiple simultaneous editors, add optimistic concurrency through a base
revision or ETag. A debounce queue alone prevents local overlap but not
last-writer-wins loss between browsers.

### 7.8 Canvas Verification

- [ ] Visual-only mode has no reachable execution path.
- [ ] Only allow-listed node definitions appear in the library.
- [ ] Invalid schema, duplicate IDs and dangling references are rejected.
- [ ] Cursor-anchored zoom preserves the world point under the pointer.
- [ ] Selection, copy/paste and undo preserve internal connections.
- [ ] Container insertion and reorder preserve unique membership.
- [ ] Every supported library node can move into and out of a Container, and a
      save/reload round trip preserves its visual identity, complete state,
      controls, actions and attached assets.
- [ ] A contained text field keeps the full-node width ratio within `0.12` and
      follows container resizing.
- [ ] Text editing never starts drag or canvas pan.
- [ ] Autosave serializes overlapping changes and reports failure.
- [ ] Revision restore produces a new checksummed revision.
- [ ] Off-screen culling does not remove selected or dragged items.
- [ ] Destroying and remounting does not duplicate listeners or observers.

### 7.9 Browser-Backed Document Nodes

A visual canvas may need a second, non-executable node family whose purpose is
to attach source material to the diagram. Keep this node distinct from the
descriptive text node: text parameters belong to the graph model, while a
document node owns an asset reference and explicit file actions.

The reference profile supports four document families:

| Family | Accepted representation | Open behavior |
| --- | --- | --- |
| PDF | A file with a PDF signature and `.pdf` name | Open a short-lived `blob:` URL with the fixed `application/pdf` MIME type |
| Markdown | Valid non-empty UTF-8 text without null bytes and a `.md` name | Open as `text/plain;charset=utf-8`; do not add an application-specific renderer |
| Word document | A valid OOXML ZIP package with `.docx`, `[Content_Types].xml` and `word/document.xml` | Hand the fixed DOCX MIME type to the browser; the browser may open, delegate or download according to installed capabilities |
| Native graph project | A UTF-8 JSON document using the supported graph format and schema version | Parse and validate it, then open it in a separate editor tab without replacing the authoritative host project |

Do not promise that every browser renders every office format inline. The
portable contract is that **Open** delegates to the browser or an existing
editor capability, while **Download** always produces the original bytes with
a safe filename. A separate PDF, Markdown or office reader is unnecessary.

#### Node Definition And Visual Contract

Use a declarative capability tag such as `browser-document` instead of
hard-coding a host-specific node type inside the shared renderer. A recommended
definition has:

- one optional generic input and output when visual relationships are useful;
- one `file` parameter that stores an asset ID, not a platform path;
- an `accept` allow-list for PDF, Markdown, DOCX and the configured native
  graph-project suffixes;
- preview-sized default geometry, because file identity and three actions need
  more vertical room than a scalar parameter;
- no side effects and no reachable execution behavior in a visual-only host;
- container compatibility enabled only when the compact contained-node renderer
  preserves the same attached-file identity, type and size presentation and
  exposes Open, Download and Upload/Replace without clipping or substituting a
  generic parameter summary.

The node body has two states:

```text
EMPTY                           ATTACHED
+--------------------------+    +--------------------------+
| +  Attach a document     |    | FILE  architecture.pdf  |
|    PDF · MD · DOCX · ... |    |       PDF · 820 KB       |
| [ Upload ]               |    | [Open][Download][Replace]|
+--------------------------+    +--------------------------+
```

The filename is the primary label and is ellipsized with its full value in a
tooltip. The second line shows normalized type and size. Actions wrap rather
than overflow at the minimum width. Drag-and-drop and the Upload button invoke
the same import transaction. Read-only mode keeps Open and Download available
but disables Upload and Replace.

#### Import And Persistence Transaction

Treat import as one atomic command:

1. Enforce the byte limit before reading the file.
2. Read the browser `File` once. Copy `name`, `type` and `size` explicitly;
   these properties may live on the prototype and disappear during object
   spread.
3. Detect and validate the real content independently of the browser-supplied
   MIME type.
4. Compute a cryptographic checksum over the original bytes.
5. Create an asset reference with stable ID, safe original name, normalized
   MIME type, byte size, checksum and storage mode.
6. Persist the bytes and reference before assigning the asset ID to the node.
7. Replace the node's previous asset reference in the same graph mutation.
8. Remove the previous asset only when no other node references it.
9. Trigger normal autosave and show a visible success or validation message.

An asset registry that returns bytes from `import()` but retains only the
reference is incomplete: reload will leave a convincing node with a missing
file. Test persistence across a real host save and browser reload.

For small, portable diagrams, bytes may be embedded as canonical base64 inside
the versioned project. The demonstrated bounded profile uses a `4 MiB` per-file
limit and an `8 MiB` serialized-project limit. Base64 adds roughly one third to
the byte count, so the project limit must include that expansion plus graph
metadata. For larger assets, use content-addressed host storage and keep only a
checksummed, authorization-scoped reference in the project. Never silently
fall back from durable storage to an in-memory object URL.

Embedded storage simplifies backup and revision restore but duplicates bytes
across immutable revisions. Content-addressed storage reduces that duplication
but requires reference counting, garbage collection, authorization and backup
coverage. Choose the mode deliberately and document its recovery behavior.

#### Browser Open And Download Lifecycle

For an embedded asset, decode only after the operator presses Open or Download.
Create a `Blob` with a MIME type selected from the validated format enum, never
from mutable project metadata. Opening uses a new browser tab with no opener
relationship. Download uses an anchor with the `download` attribute and a
filename stripped of path separators and control characters.

Object URLs are capabilities and consume browser memory. Do not create them
during node render or retain them in serialized metadata. Revoke a download URL
immediately after dispatch. Keep an Open URL only long enough for the new tab to
load, then revoke it; also revoke all outstanding URLs on editor destruction.

Native graph projects are different from documents: decode JSON, validate the
format and supported schema again, create a new editor tab, and only then load
the project. Never replace the current authoritative graph before validation,
and do not execute imported nodes merely because their definitions exist.

#### Security Validation

The UI `accept` attribute is a convenience, not a security boundary. Repeat
validation at the authoritative save or upload endpoint:

- allow-list storage modes and reject remote HTTP assets unless the product has
  a separately designed fetch policy;
- require canonical base64 when bytes are embedded;
- compare decoded length with declared size and enforce both file and whole-
  project limits;
- require and recompute SHA-256, then reject a missing or mismatched checksum;
- bind each format enum to one fixed MIME type and allowed filename suffix;
- check `%PDF-` for PDF;
- decode Markdown with fatal UTF-8 validation and reject null bytes;
- verify ZIP magic and required OOXML members for DOCX;
- parse graph JSON and require both supported format and schema versions;
- reject HTML, SVG, JavaScript and arbitrary `data:` or remote URLs in this
  node profile.

Fixed MIME mapping is essential. Opening attacker-controlled bytes as
`text/html` from a same-origin `blob:` URL can turn a document feature into a
script-execution path. Content Security Policy remains defense in depth, not a
substitute for file validation.

#### Document-Node Verification

- [ ] The library exposes descriptive and document node families separately.
- [ ] Upload button and file drop use one validation/import function.
- [ ] PDF, UTF-8 Markdown, real DOCX and supported graph JSON are accepted.
- [ ] Renamed arbitrary ZIP, HTML, malformed JSON and over-limit files are
      rejected with visible errors.
- [ ] The attached filename, type, size, Open, Download and Replace survive
      host save and full browser reload.
- [ ] Moving an attached document node into or out of a container preserves its
      visual identity, original bytes and every file action; the compact card
      remains usable at the minimum container width.
- [ ] Downloaded bytes and checksum equal the imported file.
- [ ] Graph Open creates a separate validated editor tab.
- [ ] Replace removes an unreferenced old asset but preserves shared assets.
- [ ] Read-only mode disables mutation and retains safe Open/Download.
- [ ] No object URL is serialized; every created URL is eventually revoked.
- [ ] Server validation rejects forged MIME, size, checksum and storage mode.

## 8. Dependency Correlation Graphs

A dependency correlation graph answers a different question from an editable
node canvas. The canvas is an authoring surface; the correlation graph is a
derived projection of authoritative records. Operators move nodes to inspect
the layout, but dragging does not rewrite the underlying relationships.

### 8.1 Bipartite Data Model

The implemented pattern is a bipartite graph:

- entity nodes represent domain records or fixed overview blocks;
- property nodes represent reusable attributes from a shared library;
- an undirected visual edge connects a property to every entity where that
  property is placed;
- entity-to-entity and property-to-property edges are not generated.

The derivation algorithm:

1. Build the valid entity set from fixed blocks and current domain records.
2. Build a property map from the shared library.
3. Add property records found in placements even if the library is temporarily
   incomplete, without replacing the canonical instance.
4. For each valid entity, de-duplicate its placed property IDs.
5. Emit one edge from the namespaced property node ID to that entity ID.
6. Keep library properties with degree zero so the graph can expose unused
   definitions.

IDs for different node families MUST be namespaced before entering one map.
Labels are presentation only and may repeat.

### 8.2 Correlation Score

The displayed percentage measures reuse of properties across entities, not
graph density in the general graph-theory sense.

For `P` property nodes, `E` entity nodes and `c(p)` distinct entities using
property `p`:

```text
score = 100 / P * sum(max(0, c(p) - 1) / (E - 1))
```

Return zero when there are no properties or fewer than two entities. A
property used by only one entity contributes zero. A property used by every
entity contributes one before the final percentage conversion. Round the
result to two decimals and compute it on the server from de-duplicated stable
IDs; the client calculation is only a display fallback.

### 8.3 Persisted Structure

The reusable state consists of:

| Structure | Meaning |
| --- | --- |
| Description map | Text keyed by entity/block ID |
| Placement map | Ordered property records keyed by entity/block ID |
| Property library | Canonical reusable property records |
| Graph settings | Presentation and force parameters |

The server creates defaults when no state exists and merges missing graph
settings on read and write. The reference boundary rejects more than 5,000
library records or more than 10,000 placement-map keys. Those storage limits do
not imply that a browser can animate that many nodes.

The browser caches the same state locally for immediate continuity and queues a
server update about `350ms` after changes. Server state wins when it contains
authoritative property data; a non-empty local state may seed an empty server.
For a multi-user system, replace this implicit merge with revisioned optimistic
concurrency and an explicit conflict path.

### 8.4 Visual Composition

- The graph fills a bordered work area with height
  `calc(100vh - 78px)` and minimum height `520px`.
- The Canvas 2D element fills the area, disables browser touch gestures and
  uses grab/grabbing cursors.
- The backing bitmap uses device pixel ratio capped at `2` to preserve clarity
  without unbounded GPU memory.
- Background is the configured dark surface.
- Links are straight, use the 50%-light structural color and render at `0.72`
  global alpha.
- Entity circles use the accent color by default. Property circles use the
  light color. Empty color overrides mean “follow the current theme”.
- A node's radius is the configured base multiplied by connection growth:
  `1 + min(0.25, sqrt(degree) * 0.06)`. Highly connected nodes are therefore at
  most 25% larger.
- Labels use an `11px` monospace screen-space size and start just to the right
  of the circle. Label opacity is `1 - text_fade`.
- The graph score is fixed `14px` from the top and left, accent-colored,
  `18px`, bold and non-interactive.
- A two-item legend identifies the node families by text and color.

Labels currently have no collision avoidance, wrapping or truncation. A port
to dense production data SHOULD add hover detail, bounded labels and a
decluttering strategy rather than drawing thousands of overlapping strings.

### 8.5 Control Panel

The control panel is an overlay at `top: 12px; right: 12px`, width
`min(280px, calc(100% - 24px))` and maximum height
`calc(100% - 24px)`. It uses a middle border, `12px` padding and gap, 94%-dark
translucent fill, `8px` backdrop blur and internal scrolling with a hidden
visual scrollbar.

It starts collapsed. Only a full-width Expand/Collapse button remains visible;
display controls, force controls and legend are hidden. Expanded sections use
`10px` top padding, a structural divider and `8px` internal gaps. At narrow
widths the panel maximum width reduces to `260px`.

Every range control displays its current numeric output and updates the graph
immediately. Color controls include Reset, which clears the override and
returns to the live theme rather than copying today's theme hex value.

### 8.6 Settings And Defaults

| Setting | Default | UI range and step | Actual effect |
| --- | ---: | --- | --- |
| Property color | Theme light | Color plus reset | Fill of property nodes; empty value tracks theme |
| Entity color | Theme accent | Color plus reset | Fill of entity nodes; empty value tracks theme |
| Text fade | `0.15` | `0-1`, step `0.05` | Constant label opacity is `1 - value`; `1` hides labels |
| Node size | `6` | `2-18`, step `1` | Base world-space circle radius before degree growth |
| Link thickness | `1` | `0.5-6`, step `0.5` | Screen-space line width |
| Animate | enabled | Checkbox | Enables or pauses force integration |
| Center force | `0.006` | `0-0.05`, step `0.001` | Pull toward world origin on each step |
| Repel force | `1800` | `0-3000`, step `50` | Pairwise inverse-square repulsion |
| Link force | `0.025` | `0-0.15`, step `0.005` | Spring correction toward desired distance |
| Link distance | `150` | `30-300`, step `5` | Desired world-space edge length |

“Text fade” is not a zoom threshold in the reference algorithm; it is a direct
opacity control. Name it `Label opacity` or implement true zoom-dependent fade
in a new system so the label matches behavior.

UI range attributes are not server validation. Persisted settings MUST use a
typed schema that rejects non-finite numbers, clamps or rejects values outside
the documented ranges and ignores unknown fields deliberately.

### 8.7 Initial Layout And Force Simulation

Initial positions are deterministic from stable IDs. Two independent hashes
select polar angle and a radius beginning at `80` and growing with the square
root of node count, capped by a `360`-unit spread contribution. Rebuilding the
graph reuses current position and velocity for IDs already present, reducing
visual jumps.

Each animation step applies:

1. Pairwise inverse-square repulsion with a minimum squared distance of `64`.
2. A spring on every link proportional to
   `(current_distance - desired_distance) * link_force`.
3. Center force proportional to distance from origin.
4. Velocity damping by `0.82`.
5. Position integration for every node except the node currently dragged.

Dragging writes the pointer's world position directly and zeroes velocity.
After release, the node is not pinned; forces may move it again. If persistent
manual layout is required, add explicit pinned coordinates to the authoritative
presentation state rather than confusing temporary drag position with saved
domain relationships.

### 8.8 Navigation And Hit Testing

- Pointer down uses reverse paint order and selects a node within its visual
  radius or at least a `12px` screen-space hit radius.
- Dragging a hit node moves it. Dragging empty space pans by client-pixel delta.
- Wheel zoom is clamped from `0.25` to `4`.
- Double-click resets pan and zoom to `{x: 0, y: 0, scale: 1}`.
- ResizeObserver rebuilds the backing bitmap and redraws at the new size.

The reference correlation view zooms around the canvas center. A new
implementation SHOULD use cursor-anchored zoom for consistency with the
authoring canvas, unless centered zoom is an intentional product rule.

The derived graph currently has no keyboard node navigation, selection state,
tooltip or open-details action. If it becomes more than a passive visualization,
provide an accessible parallel table, keyboard traversal or a semantic list of
relationships. Canvas pixels alone do not form an accessibility tree.

### 8.9 Performance And Lifecycle

Pairwise repulsion is `O(N^2)` per animated frame. It is suitable only for a
bounded moderate graph. Storage limits in the thousands are far above a safe
interactive force-layout limit.

A scalable port MUST:

- define a separately measured render/animation node cap;
- move layout to a worker or use a Barnes-Hut/quadtree approximation above the
  small-graph threshold;
- stop requesting frames when the view is hidden;
- use invalidation-based drawing when animation is disabled;
- avoid rebuilding data for presentation-only changes;
- cap label work and consider level-of-detail rendering by zoom;
- cancel animation and ResizeObserver on teardown.

The reference loop skips physics while the view is inactive but continues
requesting and drawing frames. Treat that as an optimization gap, not a pattern
to reproduce.

### 8.10 Dependency Graph Verification

- [ ] Node families and IDs cannot collide.
- [ ] Duplicate placement does not create duplicate edges.
- [ ] Invalid or deleted entities do not leave dangling edges.
- [ ] Degree and the correlation score use unique entity/property pairs.
- [ ] Server and client score agree for empty, single-use, partially shared and
      fully shared fixtures.
- [ ] All settings load defaults, persist, reset to theme and validate ranges.
- [ ] Deterministic initial positions are stable across reloads.
- [ ] Pan, zoom, drag, reset and high-DPI resize behave correctly.
- [ ] Animation off produces no physics movement and no unnecessary redraw
      loop.
- [ ] The measured graph cap keeps frame time within the product budget.
- [ ] A non-canvas accessible relationship representation is available.

## 9. Responsive And Accessibility Rules

- At approximately `1000px`, multi-column work areas become one column.
- Forms and dense list rows collapse before text overlaps.
- Fixed-format controls use `minmax()`, `aspect-ratio`, explicit bounds and
  deliberate overflow handling.
- Hide a visual scrollbar only when wheel, touch and keyboard scrolling remain
  available and the scroll position is not essential information.
- Every icon-only command has an accessible label.
- Native interactive elements remain keyboard reachable.
- Status is expressed through text as well as color or animation.
- Reduced-motion mode disables non-essential scale and movement.
- Contrast is rechecked after user theme changes.
