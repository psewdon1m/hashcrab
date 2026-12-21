# Part VI. Unified Acceptance Checklist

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
## 35. Interface

- [ ] Theme derives from dark, light and one accent color.
- [ ] Outline hierarchy uses 100/75/50 opacity.
- [ ] Keyboard focus, disabled and pending states preserve geometry.
- [ ] Login, password, token and verification inputs are application-rendered
      empty on every first open and reset; no default administrator, example or
      previously submitted credential is present in markup or initialization.
- [ ] Sidebar behavior, persisted order and narrow-screen fallback work.
- [ ] Overlays center on open, remain within the viewport and use explicit
      confirmations.
- [ ] Mutations show pending and final notices.
- [ ] Search, collection metrics and page-level actions share one sticky command
      bar above the list and remain visible during list scrolling.
- [ ] Filtered lists preserve clear result counts and disable ambiguous reorder.
- [ ] A visual-only node canvas exposes no execution path and loads only
      allow-listed node definitions.
- [ ] Every supported node can enter and leave a Container without losing its
      recognizable visual representation, functional controls, actions, state
      or assets; full and contained text nodes preserve proportional editable
      width.
- [ ] A browser-document node validates content and size on client and server,
      persists the original bytes or a durable checksummed reference, and
      survives reload.
- [ ] Document Open delegates to the browser or an existing graph editor;
      Download preserves bytes, object URLs are short-lived, and forged MIME
      metadata cannot create executable content.
- [ ] A dependency graph derives edges from authoritative records, validates
      every setting and provides a non-canvas accessible representation.
- [ ] Graph animation and redraw stop when hidden or disabled, and measured
      limits protect frame time.
- [ ] Responsive screenshots contain no overlap.
- [ ] Every mutation that affects protected state writes an audit event.

## 36. Logging

- [ ] Database audit is bounded by count, age and bytes.
- [ ] Every file and complete log directory have byte and age budgets.
- [ ] Container and host journals have rotation/retention, not only rate limits.
- [ ] Log writes and tail reads do not load complete files on the main thread.
- [ ] Redaction is recursive and central.
- [ ] Web queries are paginated and hard-capped.
- [ ] ZIP generation streams or spools within RAM and temporary-disk budgets.
- [ ] Archive contains manifest, events, README and detailed `errors.json`.
- [ ] Export is authorized, audited and sent with no-store headers.

## 37. Backup And Restore

- [ ] Backup scope and replace/merge semantics are explicit.
- [ ] Required authoritative state and recovery metadata are present.
- [ ] Plaintext secrets, `.env`, caches and reproducible binaries are absent.
- [ ] Every archive member has a digest, size and record count.
- [ ] Compressed, uncompressed, per-member, count and ratio limits are enforced.
- [ ] All validation completes before live mutation.
- [ ] Restore is transactional or has an equally strong rollback boundary.
- [ ] External decryption-key recovery is documented and tested.
- [ ] A real round-trip and a failed-restore rollback test pass.

## 38. Deployment

- [ ] One bootstrap command prepares verified, root-owned files.
- [ ] Operator edits only the documented `.env` group.
- [ ] Generated secrets and release locks are machine-owned.
- [ ] Safe extraction and exact image digest checks run before start.
- [ ] Compose or system-service configuration validates before mutation.
- [ ] Health checks gate success and diagnostics remain bounded.
- [ ] Existing installations use update/repair, not destructive re-bootstrap.

## 39. CI, Release And Update

- [ ] Release publication starts only from the intended semantic version tag.
- [ ] A separate pre-merge pipeline gives earlier feedback.
- [ ] Tests, builds and smoke checks finish before publication.
- [ ] Cross-repository dependencies are version- and checksum-pinned.
- [ ] The manifest binds role, version, artifact digest and compatibility.
- [ ] The updater independently resolves artifacts and cannot receive arbitrary
      URLs, images or commands from the web application.
- [ ] A verified backup exists before mutation.
- [ ] Pull precedes atomic image/version replacement.
- [ ] Health failure triggers tested rollback.
- [ ] Job and backup persistence are count- and age-bounded.
- [ ] Interrupted jobs have an explicit startup reconciliation policy.
- [ ] Updater self-update retains the old binary until new health succeeds.
- [ ] Portable clients verify a signed manifest from a prior trust anchor and
      checksum artifact bytes after download.
- [ ] Security documentation distinguishes implemented guarantees from trust
      assumptions and known gaps.

## 40. Definition Of Done

The system is unified only when the same limits and states are visible in four
places:

1. configuration defaults;
2. runtime enforcement;
3. operator UI and documentation;
4. automated tests.

A value displayed but not enforced is not a limit. A backup never restored in
a clean environment is not a recovery mechanism. A checksum without a trusted
source is not publisher authentication. A process that started but failed its
health contract is not a successful deployment.
