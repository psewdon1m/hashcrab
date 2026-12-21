# Part IV. Bootstrap And Deployment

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
## 18. Operator Experience: Prepare, Configure, Install

Initial deployment is intentionally a two-stage workflow with one download
command and one local install command:

```text
1. Run one HTTPS bootstrap command.
2. Edit only the OPERATOR INPUT section of the generated .env file.
3. Run the installed service installer command.
```

A generic bootstrap invocation may look like:

```sh
curl --proto '=https' --tlsv1.2 --fail --show-error --location \
  '<pinned-bootstrap-url>' | sudo sh
```

The URL is a placeholder. Production documentation SHOULD bind the bootstrap
itself to an immutable revision or publish and verify it through a trusted
package/signature channel. Later bundle checksum verification does not protect
a malicious mutable bootstrap script.

The first command prepares files; it does not pretend that unknown operator
inputs can be guessed safely. It ends by printing the exact `.env` location,
the section the operator may edit and the exact local command for installation.

## 19. Bootstrap Responsibilities

The root bootstrap MUST:

1. Refuse an unsupported operating system or architecture.
2. Install only the small prerequisite set needed for secure download,
   checksum verification and extraction.
3. Query a fixed release source and choose the highest allowed stable,
   non-draft semantic version.
4. Download a narrow release manifest over HTTPS.
5. Validate manifest schema, component role, exact tag/version binding,
   allow-listed artifact host, bundle digest and immutable image reference.
6. Download with retry, connection timeout and a size limit.
7. Verify the complete bundle SHA-256 before extraction.
8. Reject absolute paths and `..` traversal entries.
9. Extract without archived owner or permission metadata.
10. Install into a fixed root-owned directory.
11. Call the bundled installer in `prepare` mode.
12. Install a small administrative wrapper in the system path so later install,
    status and repair actions do not depend on the current working directory.

The bootstrap SHOULD refuse to overwrite an already prepared installation.
Existing installations go through the updater or an explicit repair path.

## 20. Environment File Contract

The generated `.env` file uses mode `0600` and four visually separated groups:

| Group | Written by | Examples of content |
| --- | --- | --- |
| Operator input | Human | Public URL, administrator login, strong password, certificate name, selected port, upstream endpoint |
| Generated secrets | Prepare script | Session secret, database password, local update-control token |
| Release lock | Verified manifest | Semantic version and immutable image digest |
| Runtime defaults | Bundle | Listen address, timeouts and non-secret feature defaults |

Only the operator-input group is edited manually. Generated secrets use a
cryptographically secure random generator and are never printed. Machine-owned
values are rewritten through a mode-`0600` temporary file and atomic rename.

Before start, validation MUST reject:

- unchanged placeholders or known example credentials;
- weak passwords according to the service policy;
- a public endpoint that is not valid HTTPS;
- malformed or missing integration credentials;
- an out-of-range port or conflict with a protected host service;
- a missing certificate when TLS termination is local;
- an image that is not an allow-listed registry reference with a full SHA-256
  digest.

The application backup MUST NOT contain `.env`. Disaster recovery of deployment
secrets is a separate encrypted procedure.

## 21. Install Script Responsibilities

For a containerized service, the local installer:

1. Requires root only for host mutations.
2. Verifies the container engine, HTTPS client, cryptographic utility and
   Compose v2.
3. Validates operator input and release-lock values.
4. Pulls the exact image by digest before changing runtime state.
5. Installs or reuses one host updater and registers this local service with a
   separate control token.
6. Runs `docker compose config` as a fail-fast syntax and substitution check.
7. Starts the project detached.
8. Polls a loopback health endpoint with a bounded timeout.
9. On timeout, prints service status and only a bounded diagnostic tail.
10. Exits nonzero unless the service is healthy.

The Compose production definition MUST rotate container logs, run application
containers as non-root where possible, drop capabilities, enable
no-new-privileges, use a read-only root filesystem where compatible and publish
application ports on loopback unless public exposure is explicitly required.

For a host-native daemon, the installer additionally verifies the exact OS and
architecture, checks system-service availability, copies configuration with
restricted owner/group, copies TLS material with restrictive modes, installs
the verified package, verifies any required host-management utility and its
protocol compatibility, enables the unit and checks HTTPS health. It SHOULD
NOT silently change the firewall; it reports the port that an operator may
choose to open.

## 22. Deployment Security And Limits

- The bundle checksum covers packages and bundled scripts, but the manifest
  still needs an authenticated source.
- An immutable image digest is the installed identity; a mutable tag is only a
  publishing convenience.
- Release values and generated secrets are never accepted from a web request
  during local installation.
- Archive extraction never preserves owner, group, setuid bits or arbitrary
  permissions.
- Health success is based on the running service, not on a successful process
  start command.
- Diagnostic failure output is bounded, for example to the most recent 100
  lines.
- A local loopback check that skips certificate-chain verification proves
  process reachability but not public TLS correctness. When public routing is
  part of the contract, run a second verified HTTPS check.
- Copying an integration token from a neighboring root-readable environment
  file is an implemented convenience pattern, but it increases coupling. A
  new design SHOULD prefer an explicit secret handoff or secret store.
- Root performs installation; the installed workload uses the least-privileged
  account available.

## 23. Deployment Verification

- [ ] The documented first step is one command and ends at a clear operator
      input boundary.
- [ ] Bootstrap identity is immutable or independently authenticated.
- [ ] Manifest version and component role match the selected tag exactly.
- [ ] Bundle bytes are checksum-verified before safe extraction.
- [ ] `.env` is created once with mode `0600`; placeholders cannot start.
- [ ] Internal secrets are generated automatically and never printed.
- [ ] The image is pulled by digest.
- [ ] Compose configuration is validated before start.
- [ ] A bounded loopback and, where required, public health check gates success.
- [ ] Re-running bootstrap cannot overwrite an existing deployment silently.
- [ ] Failure diagnostics and container logs are bounded.
- [ ] Host-native installation validates certificate, protected-port conflict,
      service state and health.
