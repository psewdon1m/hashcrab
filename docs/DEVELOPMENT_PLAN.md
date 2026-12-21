# План разработки baseline MVP

## Порядок

### Milestone 0 — Contracts

- нормативные документы;
- ADR;
- JSON/event contracts;
- logical database model;
- acceptance checklist.

Выход: спорные P0-решения закрыты до появления production data.

### Milestone 1 — Vertical slice

Один site, один stratum из шести страниц:

```text
generate → Nginx log → ingest → encrypt/fingerprint
→ classify → aggregate → API → dashboard
```

Выход: интеграционный тест проверяет весь путь.

### Milestone 2 — Full corpus

- 3 sites;
- 4 hubs × 3 tiers × 6 pages;
- 2/2/2 treatment balance;
- 216 experimental и 243 indexable pages;
- manifests, hashes и Nginx maps;
- offline preflight.

### Milestone 3 — Reliable observation

- durable cursors;
- rotation;
- duplicates/collisions;
- dead letters;
- versioned registries/classification;
- reclassification;
- aggregation snapshots.

### Milestone 4 — Operations

- dashboard/API;
- authentication;
- alerts/safety;
- backups and verified restore;
- retention;
- baseline report.

### Milestone 5 — Baseline readiness

- remote preflight;
- million-event stress;
- load/soak;
- restore drill;
- acceptance closure;
- Day-0 release artifact.

## Repository layout

```text
cmd/hashcrab/              CLI entry point
internal/config/           versioned configuration
internal/corpus/           assignment and site generation
internal/events/           schemas and validation
internal/store/            migrations and repositories
internal/ingest/           tailer and reconciliation
internal/privacy/          encryption and fingerprints
internal/classify/         registry and classifier
internal/aggregate/        observations and summaries
internal/control/          API, dashboard and auth
internal/ops/              backup, safety, preflight
web/                       embedded templates/assets
config/                    non-secret lab definitions
deploy/nginx/              edge configuration
deploy/systemd/            production units
schemas/                   published JSON schemas
testdata/                  deterministic fixtures
dist/                      generated, not source-edited
```

## Definition of done

Функция считается завершённой, если:

- контракт документирован;
- unit tests покрывают нормальные и граничные случаи;
- интеграционный путь проходит;
- ошибочное состояние наблюдаемо;
- данные версионируются;
- failure не нарушает data-plane invariant;
- operator runbook обновлён.

## Implementation status на 2026-08-19

- Milestones 0–4: реализованы и покрыты unit/integration/race tests.
- Milestone 5 repository gates: offline/live-registry preflight, million-event stress,
  clean restore, Nginx/ShellCheck и release workflow выполнены.
- Milestone 5 environment gates: реальные DNS/TLS, Search Console/Bing, editorial
  review и 24-hour soak выполняются оператором на выбранном VPS до Day 0.

Подробное evidence находится в [Verification report](VERIFICATION_REPORT.md).
