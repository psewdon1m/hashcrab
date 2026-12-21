# Стратегия тестирования

## Принцип

Baseline допускается только по наблюдаемым проверкам. Наличие кода или backup-файла не является доказательством корректности.

## Unit tests

- deterministic seeded assignment и баланс 2/2/2 в каждом stratum;
- canonical path и route taxonomy;
- SHA-256 content snapshots;
- schema validation и normalization;
- AES-GCM round trip и wrong-key rejection;
- HMAC fingerprint и dual epoch;
- CIDR/UA classification;
- exposure idempotency;
- coverage denominator;
- Machine Adoption в диапазоне 0..1;
- repeat metrics;
- internal traffic exclusion;
- safety threshold state machine;
- report snapshot hashing.

## Integration tests

- source JSONL → request facts/private/exposure;
- duplicate delivery с тем же payload;
- collision с другим payload;
- malformed/corrupted/oversized lines;
- incomplete trailing line;
- rename/create rotation;
- copytruncate generation;
- process restart с committed cursor;
- simulated SQLite BUSY/LOCKED;
- classifier version и registry version;
- reclassification без изменения старых events;
- aggregation rerun/idempotency;
- API authentication и private-data absence;
- backup → clean restore → integrity check.
- configured backup-size rejection до публикации destination;
- operational alert open → recovery → close для local health checks.

## Reconciliation stress

Обязательный pre-baseline прогон:

```text
source events: >= 1,000,000
rotations: rename/create and copytruncate
duplicates: controlled percentage
corrupted lines: controlled percentage
request-ID collisions: at least one
forced process terminations: multiple phases
SQLite lock: sustained interval
disk pressure: warning, limited and safety states
```

Успех:

- reconciliation equality для каждой generation;
- ни одна complete line не исчезла;
- duplicates не породили вторые facts;
- collision не принят как duplicate;
- cursor не перескочил непринятую строку;
- ingestion восстанавливается без ручной правки БД;
- итоговая доля необъяснимых потерь равна нулю.

## Load/soak

До baseline выполняется минимум 24-часовой soak на 10× ожидаемого среднего трафика с реалистичными bursts.

Измеряются:

- edge latency и availability;
- ingestion events/sec;
- p95 ingestion lag;
- queue length;
- SQLite/WAL growth;
- classification backlog;
- disk growth per million events;
- API response latency;
- memory/CPU.

Конкретный production envelope фиксируется после измерения, а не предполагается из размера VPS.

## Failure tests

- kill observer/classifier/aggregator/API;
- reboot host;
- lock DB;
- fill disk through injected disk-usage provider;
- invalidate registry update;
- corrupt backup copy;
- remove current config while last-known-good remains;
- expire encryption and HMAC epochs.

Public static content должен оставаться доступным при сбое любого observation/control component.

## Search-discovery preflight

Для каждого индексируемого URL:

- HTTP 200;
- SSR body и stable title;
- self-canonical;
- отсутствие accidental noindex;
- валидные internal links;
- sitemap membership;
- robots availability;
- feed availability;
- treatment-specific alternate surfaces;
- отсутствие machine surfaces у Base.

До Day 0 разрешена DNS verification Search Console/Bing. Публичное открытие и sitemap submission выполняются на Day 0.

## Регулярность

- после каждого логического изменения: package unit tests;
- после изменения DB/ingestion: full integration tests;
- после изменения generator: corpus snapshot/preflight;
- перед milestone: race detector, static analysis и full suite;
- перед baseline: million-event reconciliation, soak и restore drill.
