# System Unification Specification — Implementation Orchestrator

This document is the entry point for the system-unification engineering guides
stored in this directory. It tells an implementer which documents apply, how to
sequence the work, which evidence to collect, when operator approval is
required, and how to prove completion.

Detailed requirements live in the linked documents. This orchestrator does not
weaken, summarize away or replace their normative rules.

The key words **MUST**, **MUST NOT**, **SHOULD**, **SHOULD NOT** and **MAY** are
normative. Numeric defaults may change only after workload measurement, while
the safety property behind every limit MUST be preserved.

## 1. Mandatory Material-Divergence Protocol

During implementation, compare every applicable guide with the behavior that
already exists in the target project. A difference is **material** when it
changes observable behavior, UI or UX, accessibility, a data or API contract,
persistence, security or trust boundaries, limits, deployment, update or
recovery behavior, compatibility, search visibility, machine-readable output,
or operator workflow.

Neither the existing project nor these guides automatically wins when a
material difference exists. The implementer MUST NOT silently replace the
existing behavior and MUST NOT silently depart from an applicable guide.

When a material difference is found, the implementer MUST:

1. pause the affected decision while continuing only independent work that
   cannot prejudice the decision;
2. notify the operator before implementing the divergent behavior;
3. provide a material-divergence report using the template below;
4. ask the operator explicitly which option to apply;
5. record the decision and rationale before resuming the affected work;
6. update the implementation plan, acceptance criteria and rollback plan to
   reflect the decision.

Silence is not approval. If the difference exposes an immediate security,
data-loss or de-indexing risk, report it as urgent and avoid destructive
action; make only previously authorized, reversible containment changes until
the operator decides.

### 1.1 Required Material-Divergence Report

```text
Material divergence: <short title>

Applicable guide:
- document and section:
- normative rule:

Observed implementation:
- behavior:
- evidence: <files, lines, configuration, tests or runtime observations>

Difference:
- exact mismatch:
- why it is material:

Impact:
- users and operator workflow:
- data and compatibility:
- security and operations:
- migration and rollback:

Options:
1. preserve the current implementation;
2. adopt the guide;
3. use a staged compatibility or migration path;
4. another evidence-backed option, if needed.

Recommendation:
- preferred option and reasons:
- verification required:

Operator decision requested:
- Which option should be implemented?
```

## 2. Document Map

| Document | Primary scope | Apply when |
| --- | --- | --- |
| [Part I. Interface And Interaction Unification](./PART_I_INTERFACE_AND_INTERACTION_UNIFICATION.md) | UI foundations, interaction, navigation, collection toolbars, node canvases, dependency graphs, responsive behavior and accessibility | The system has an operator or end-user interface |
| [Part II. Observability, Audit And Log Export](./PART_II_OBSERVABILITY_AUDIT_AND_LOG_EXPORT.md) | Structured events, redaction, retention, disk and RAM limits, log views and secure downloads | The system emits, stores, displays or exports logs or audit events |
| [Part III. Backup And Recovery](./PART_III_BACKUP_AND_RECOVERY.md) | Backup scope, exclusions, archive integrity, restore transactions and recovery testing | The system owns authoritative or operator-managed state |
| [Part IV. Bootstrap And Deployment](./PART_IV_BOOTSTRAP_AND_DEPLOYMENT.md) | One-command preparation, environment contract, installer behavior, deployment security and health verification | The system is installed or operated outside a developer workstation |
| [Part V. CI, Releases And Local Updates](./PART_V_CI_RELEASES_AND_LOCAL_UPDATES.md) | CI triggers, build gates, artifacts, release discovery, privileged updater, rollback and supply-chain controls | The system publishes releases or updates installed software |
| [Part VI. Unified Acceptance Checklist](./PART_VI_UNIFIED_ACCEPTANCE_CHECKLIST.md) | Cross-domain acceptance and final definition of done | Always; mark non-applicable requirements explicitly with evidence |
| [SEO and GEO Engineering Guide](<./SEO and GEO.md>) | Indexable HTML, metadata, structured data, discovery, feeds, agent interfaces, public-content generation and search observability | The product has public or intentionally indexable content |

## 3. Source-Of-Truth Rules

- The linked thematic documents are normative for their stated scope.
- This orchestrator is normative for document selection, evidence, divergence
  handling, approval and final handoff.
- Part VI integrates the other unification parts but does not replace their
  detailed acceptance criteria.
- The SEO and GEO guide is additive for public/indexable surfaces. It does not
  authorize a reduced alternate UI or an unapproved redesign.
- A requirement marked non-applicable MUST include a reason and evidence. It
  cannot be omitted merely because implementation is inconvenient.
- If two applicable rules appear incompatible, treat the conflict as a material
  divergence and request an operator decision. Do not resolve it silently by
  selecting the easier rule.
- Product-specific identifiers, paths, variable names and topology MUST remain
  in project documentation or an approved decision record, not be copied into
  these reusable guides.

## 4. Required Implementation Workflow

### 4.1 Establish Scope

1. Identify the deployable units, user-facing surfaces, authoritative data,
   public/indexable routes, operational boundaries and update mechanisms.
2. Read this orchestrator and every document that may apply.
3. Create an applicability matrix before changing code.
4. Mark each document and major section as `applicable`, `not applicable`, or
   `requires investigation`.
5. Give every `not applicable` decision a concrete reason and evidence.

### 4.2 Record The Existing Baseline

Inspect code, configuration, CI workflows, tests, runtime behavior and current
operator documentation. Record at least:

- implemented behavior and defaults;
- security and privilege boundaries;
- data ownership, persistence and migrations;
- log, backup and download limits;
- bootstrap, deployment, release and update paths;
- UI/UX and accessibility behavior;
- public rendering and discovery behavior, when applicable;
- test coverage and known unverified assumptions.

The baseline is evidence, not an instruction to preserve every historical
choice. Its purpose is to expose material differences before implementation.

### 4.3 Build The Implementation Plan

Map each intended change to:

- an applicable guide section;
- current implementation evidence;
- acceptance tests;
- migration and rollback needs;
- required operator decisions;
- dependencies on other work.

Do not begin a change whose material divergence is waiting for an operator
decision. Independent, reversible work may continue.

### 4.4 Implement In Dependency Order

Use the following dependency order unless project evidence justifies another
order:

1. data, identity, security and trust-boundary contracts;
2. observability and bounded diagnostics;
3. backup creation, integrity and tested restore;
4. user-facing behavior, accessibility and public rendering;
5. bootstrap and deployment automation;
6. CI artifacts, release publication and updater behavior;
7. cross-domain acceptance and recovery exercises.

This is a dependency model, not permission to batch unsafe changes. For
example, an updater MUST NOT be considered complete before the backup/restore
contract it depends on has been exercised.

### 4.5 Verify At The Correct Layers

Every implemented requirement MUST be consistent across:

1. configuration defaults;
2. runtime enforcement;
3. operator UI and documentation;
4. automated tests.

Use the narrowest useful tests during implementation, followed by relevant
integration, browser, packaging, restore, deployment and update checks. Verify
negative paths and enforced limits, not only successful examples.

### 4.6 Hand Off To The Operator

The final report MUST include:

- documents and sections applied;
- sections declared non-applicable and why;
- material-divergence reports and operator decisions;
- changed behavior and preserved behavior;
- migrations, compatibility boundaries and rollback instructions;
- exact verification performed and results;
- residual risks, untested assumptions and follow-up work.

## 5. Required Work Products

| Work product | Minimum content |
| --- | --- |
| Applicability matrix | Every document and major section, status, reason, evidence and owner |
| Baseline report | Current behavior, code/config/runtime evidence, defaults and known gaps |
| Material-divergence report | Rule, evidence, mismatch, impact, options, recommendation and explicit operator decision |
| Implementation plan | Ordered changes, dependencies, acceptance tests, migration and rollback |
| Verification matrix | Requirement mapped to enforcement point and test result |
| Operational handoff | Deployment, monitoring, backup, restore, update, rollback and known limitations |

These artifacts may live in the project's normal planning and decision system;
they do not have to be added to this reusable specification repository.

## 6. Cross-Document Completion Gate

Implementation is complete only when:

- every relevant document was evaluated through the applicability matrix;
- every material difference was reported and explicitly decided by the
  operator;
- decisions are reflected in code, configuration, tests and operator
  documentation;
- configured limits are enforced at runtime;
- backup and restore were exercised with realistic state;
- deployment health checks and failure diagnostics were exercised;
- release/update rollback was tested when updates are in scope;
- public source HTML, metadata and discovery were tested when SEO/GEO is in
  scope;
- applicable Part VI items pass, and exclusions contain evidence;
- the final handoff identifies residual risks without presenting assumptions
  as verified guarantees.

A displayed but unenforced limit is not complete. A backup never restored is
not a recovery mechanism. A checksum without a trusted source is not publisher
authentication. A started process that failed its health contract is not a
successful deployment. An unreported material divergence is not an accepted
implementation decision.
