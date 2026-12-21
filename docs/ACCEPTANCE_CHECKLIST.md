# Acceptance checklist baseline MVP

Каждый пункт получает статус `PASS/FAIL`, дату, версию build и ссылку на log/report evidence.

## Corpus и эксперимент

- [ ] Подтверждено владение одним зарегистрированным доменом. Все семь имён из `hashcrab hosts` находятся в его DNS-зоне. Проверены DNS и TLS для 3 public, 3 agent и 1 control.
- [ ] Проверены пары хостов и изоляция панели по [ADR-0006](adr/0006-single-domain.md). В контрольных сценариях B и B_site_1 порог `reached_sites` проходит при двух сайтах и отклоняет один. Запросы обнаружения не увеличивают охват.
- [ ] Ровно 216 experimental pages и 243 indexable pages.
- [ ] Каждый stratum содержит 2 Base, 2 Machine, 2 Gateway.
- [ ] Assignment manifest детерминирован и заморожен.
- [ ] Day-0 content snapshot содержит hashes всех artifacts.
- [ ] Deployed hashes совпадают со snapshot.
- [ ] Observation denominator зафиксирован до первого внешнего запроса.
- [ ] Cross-site report маркирован descriptive.

## Edge и discovery

- [ ] Edge генерирует уникальный request ID.
- [ ] Edge event не содержит classification fields.
- [ ] Route taxonomy корректно отличает content/assets/discovery/probe/admin.
- [ ] Limits на line/header/body/timeouts/connections активны.
- [ ] Internal/synthetic origin назначается только доверенным механизмом.
- [ ] Internal/synthetic traffic исключён из crawler metrics.
- [ ] Все timestamps UTC, NTP synchronized.
- [ ] 200/canonical/SSR/JSON-LD/internal links проверены.
- [ ] robots, sitemap и RSS проверены.
- [ ] Base не раскрывает treatment-specific machine surfaces.
- [ ] Search Console/Bing DNS ownership verified.
- [ ] Sitemap submission подготовлен для Day 0, но не выполнен заранее.

## Ingestion и приватность

- [ ] Exact IP отсутствует в request facts.
- [ ] Exact IP шифруется AES-GCM и успешно расшифровывается только правильным key epoch.
- [ ] Fingerprint имеет version и epoch.
- [ ] Dual-epoch bridge протестирован.
- [ ] Tailer переживает rename/create.
- [ ] Tailer переживает copytruncate.
- [ ] SQLite BUSY не двигает cursor.
- [ ] Incomplete line не подтверждается.
- [ ] Duplicate с тем же hash не создаёт event.
- [ ] Request-ID collision с другим hash создаёт critical dead letter.
- [ ] Invalid/oversized JSON durable dead-lettered.
- [ ] Reconciliation equality выполняется по каждой generation.
- [ ] Million-event stress test завершён без необъяснимых потерь.
- [ ] Raw/private retention jobs протестированы.

## Classification и аналитика

- [ ] Provider и agent разделены.
- [ ] Endpoint fingerprint не используется как bot identity.
- [ ] Registry versions immutable и имеют source-set hash.
- [ ] Classification append-only и привязана к classifier+registry versions.
- [ ] Reclassification не переписывает старое решение.
- [ ] Exposure создаётся без преждевременного provider identity.
- [ ] Provider identity присоединяется snapshot-aware aggregation.
- [ ] Assets/discovery/health/internal исключены из content metrics.
- [ ] Coverage denominator не меняется внутри window.
- [ ] Machine Adoption находится в диапазоне 0..1.
- [ ] Denominators показаны для package comparisons.
- [ ] Недостаточные данные дают `INSUFFICIENT_DATA`.
- [ ] Safety intervals учитываются в report.

## Operations

- [ ] Observer failure не останавливает сайты.
- [ ] Classifier/aggregator/API failure не останавливает сайты.
- [ ] Last-known-good edge configuration продолжает работать.
- [ ] Dashboard не читает SQLite напрямую.
- [ ] Dashboard защищён HTTPS и authentication.
- [ ] Private/raw data недоступны API.
- [ ] Disk thresholds и emergency mode протестированы.
- [ ] Ingestion lag/dead-letter/collision/disk/backup alerts работают.
- [ ] Backup создан.
- [ ] Backup восстановлен на чистой копии.
- [ ] Restore прошёл integrity и manifest checks.
- [ ] 24-часовой soak уложился в resource envelope.
- [ ] Dry-run baseline report воспроизводим.

## Scope

- [ ] WebGPU, mining, ledger и work requirement отключены.
- [ ] Dashboard baseline read-only.
- [ ] Factor experiments не активны.
- [ ] C4C mode равен `OFF` или `OBSERVE`.
