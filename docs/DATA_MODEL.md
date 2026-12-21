# Модель данных baseline MVP

## Общие правила

- SQLite работает с `PRAGMA journal_mode=WAL`, `foreign_keys=ON` и `busy_timeout`.
- Все timestamps хранятся как UTC RFC 3339 strings.
- Enum-подобные поля ограничиваются CHECK constraints.
- Миграции только вперёд; каждая production database хранит schema version.
- Append-only таблицы не обновляют семантические поля существующих событий.
- Большие аналитические запросы используют read models, а не исполняются на каждый dashboard request.

## Конфигурация эксперимента

### sites

`id, public_hostname, agent_hostname, topic_type, status, created_at`.

### pages

`id, site_id, stable_id, canonical_path, hub_id, page_type, complexity_tier, publication_batch, published_at, content_modified_at`.

Unique: `(site_id, stable_id)` и `(site_id, canonical_path)`.

### experiments / treatments

`experiments` хранит experiment ID, protocol version, seed version, status и даты.  
`treatments` хранит принадлежащие experiment варианты и machine capabilities.

### experiment_assignments

`experiment_id, page_id, stratum_id, treatment_id, randomization_seed_version, assigned_at, assignment_hash`.

Unique: `(experiment_id, page_id)`. После статуса RUNNING assignment immutable.

### observation_windows

`id, experiment_id, starts_at, ends_at, frozen_at, classifier_version, registry_version, aggregation_version, status`.

### observation_window_pages

Фиксирует denominator coverage на начало окна: `window_id, page_id, eligible, published_at_snapshot`.

## Immutable content

### content_snapshots

`id, version, generator_version, manifest_hash, created_at, activated_at, status`.

### content_snapshot_pages

`snapshot_id, page_id, treatment_id, published_at, canonical_hash, artifacts_json`.

`artifacts_json` содержит SHA-256 фактически развёрнутых HTML, Markdown, JSON и Evidence artifacts. Изменение хотя бы одного artifact требует нового snapshot.

## Ingestion

### ingestion_files

`id, device_id, inode, generation, path, first_seen_at, last_committed_offset,
checkpoint_hash, checkpoint_bytes, prefix_hash, prefix_bytes, eof_hash, eof_seen,
fully_ingested_at`.

Unique: `(device_id, inode, generation)`.

Prefix, checkpoint и full-EOF hashes отличают inode reuse, copytruncate и новый
файл с совпадающей последней строкой без хранения raw payload в базе.

### request_facts

Основное логическое edge-событие:

`request_id, timestamp, ingested_at, site_id, page_id, hostname, method, http_version, path_normalized, route_class, representation, status, response_bytes, latency_ms, normalized_user_agent, traffic_origin, origin_reason, origin_policy_version, experiment_id, treatment_id, edge_policy_version, content_snapshot_version, endpoint_fingerprint, previous_bridge_fingerprint, fingerprint_version, key_epoch, payload_hash, ingestion_file_id, ending_byte_offset`.

HMAC fingerprints не являются exact IP и остаются в normalized facts после удаления encrypted private row. Это обеспечивает ограниченную endpoint-based переклассификацию без восстановления исходного адреса.

Индексы:

- `timestamp`;
- `(site_id, timestamp)`;
- `(page_id, timestamp)`;
- `(route_class, timestamp)`;
- `(experiment_id, treatment_id, timestamp)`;
- `(traffic_origin, timestamp)`.

### request_private

`request_id, encrypted_source_ip, encryption_nonce, encryption_key_epoch, endpoint_fingerprint, previous_bridge_fingerprint, fingerprint_version, key_epoch, created_at, expires_at`.

Dashboard не имеет endpoint для чтения этой таблицы.

### ingestion_dead_letters

`id, ingestion_file_id, byte_offset, raw_hash, request_id, error_code, sanitized_error_message, created_at, resolved_at`.

Raw malformed payload не возвращается браузеру.

### ingestion_reconciliations

`ingestion_file_id, generation, lines_seen, events_inserted, duplicates_seen, dead_lettered, collisions_seen, last_checked_at, status`.

Инвариант:

```text
lines_seen = events_inserted + duplicates_seen + dead_lettered
```

Collision является подмножеством dead-letter.

## Identity

### providers / agents

Provider описывает организацию, agent — конкретный crawler. Метрики не объединяют агентов автоматически.

### registry_versions

`id, version, source_set_hash, created_at, activated_at, status`.

### provider_registry_sources

Хранит URL, hash, время получения, validity interval, HTTP status и schema version.

### provider_network_ranges

`registry_version_id, provider_id, agent_id, cidr, ip_version`.

### classification_events

`id, request_id, classifier_version, registry_version, claimed_agent, provider_id, agent_id, automation_class, verification_method, identity_confidence, endpoint_fingerprint, fingerprint_version, key_epoch, classified_at`.

Unique: `(request_id, classifier_version, registry_version)`.

## Experiment events

### experiment_exposure_events

`id, request_id, experiment_id, page_id, treatment_id, exposure_kind, exposed_at`.

Unique: `(request_id, experiment_id, exposure_kind)`.

### safety_action_events

`id, action_key, action, started_at, ended_at, reason, policy_version, affected_routes_json, affected_classes_json`.

## Analytics

### aggregation_runs

`id, aggregation_type, window_id, window_start, window_end, classifier_version, registry_version, input_watermark, started_at, completed_at, status, version`.

### provider_page_observations

`window_id, provider_id, agent_id, page_id, treatment_id, first_seen_at, last_seen_at, request_count, content_request_count, machine_rep_request_count, distinct_active_days, machine_rep_seen, gateway_seen, offer_seen, aggregation_run_id`.

Unique: `(window_id, provider_id, agent_id, page_id, aggregation_run_id)`.

### Read models

- `site_summary`;
- `provider_summary`;
- `experiment_summary`;
- `ingestion_summary`;
- `system_summary`.

Read models публикуются только после успешного завершения aggregation run.

## Operations

### config_versions

Хранит version, hash, actor, reason, previous version и validation result. В baseline изменения выполняются deployment pipeline.

### audit_events

Append-only login, deployment, experiment lifecycle, registry update, restore, safety и manual reclassification events.

### alerts

`id, severity, code, opened_at, closed_at, message, details_json`.

### dns_verification_cache

Хранит только HMAC endpoint fingerprint, provider/agent, результат forward-confirmed
reverse DNS, подтверждённое hostname и bounded expiry. Exact IP в cache не попадает.

### report_snapshots

`id, report_type, analysis_version, classifier_version, registry_version, aggregation_version, observation_window_id, generated_at, payload_json, payload_hash`.

### request_fact_archives

Manifest каждой sanitized gzip-выгрузки: cutoff, path, SHA-256, число событий,
временной диапазон и status. Exact IP и encrypted private rows в архив не входят.

## Retention

| Данные | Срок |
|---|---:|
| Protected raw JSONL | не более 7 дней после confirmed ingestion |
| Exact encrypted IP | 30 дней |
| request_facts online | 90 дней |
| Sanitized compressed archive | 12 месяцев |
| classification/exposure/safety events | не менее 12 месяцев |
| assignments, snapshots, registry versions, aggregates и reports | срок жизни проекта |

Retention job сначала создаёт audit event, затем удаляет данные транзакционно и публикует итоговые counters.

## Охват тематических сайтов в одном домене

В [эксперименте с одним доменом](adr/0006-single-domain.md) `baseline-protocol.v2` использует прежнее хранение расчётов `aggregate.v2`. Схемы результата и отчёта — `baseline-observation.v3` и `baseline-report.v3`. В обеих `reachedSites` считает уникальные `siteId` с квалифицированной выдачей статьи, а `machineTrafficSites` считает сайты с подтверждённым использованием машинных форматов. Диапазон каждого счётчика от 0 до 3, включая ноль. Для достаточности данных нужен только первый счётчик с порогом `reached_sites ≥ 2`.

Старые снимки v2 читаются с полями `reachedDomains`, `machineTrafficDomains` и критерием `reached_domains`. Новый эксперимент и выпуск имеют отдельные идентификаторы. Содержимое исторических записей не переписывается.

## Снимки наблюдения v2

Миграция `002_observation.sql` добавляет `content_snapshots.manifest_json`, версионированный каталог `registry_agents`, ссылку окна на снимок контента и его хеш, отдельную таблицу двух маршрутов Gateway и сохранённый `observation_results` каждого завершённого расчёта. Снимок манифеста включает имена сайтов, хосты, названия разделов, пути, назначения и хеши артефактов. Допустимые статьи закрепляются в `observation_window_pages`. Повтор импорта сравнивает хеш и допускает только те же входы для того же ID.

`request_facts.timestamp_utc` задаёт индексируемый порядок UTC с девятью знаками дробной части. Для новых окон используется полуоткрытый диапазон. `aggregation_runs.input_watermark` хранит SHA-256 области расчёта, ID и хешей фактов, ID решений классификации, относящихся к области счётчиков сверки, признаков предложения формата и интервалов защиты. Повтор без изменения входа возвращает завершённый расчёт. Один SQLite commit публикует результат и совместимые сводки.

`observation_results` хранит итоги из уникальных пар и статей. Для каждой доли сохраняются `numerator`, `denominator` и nullable `value`. Назначения берутся из каталога версии реестра. При отсутствии записи агент попадает в `unknown` и остаётся в общих расчётах. `observation_gateway` хранит попытки и выдачи отдельно по пути, сайту и подтверждённому агенту. Наблюдения привязаны к запускам, включая сводки с нулём выдач.

Фиксация сохраняет `observation_windows.frozen_run_id` после повторной сверки идентификатора входа. Первый отчёт сохраняет `payload_json` и SHA-256 канонического JSON с пустым `payloadHash`. Повторное обращение читает сохранённый снимок. Факт, поступивший после фиксации, остаётся в HTTP-диагностике. Аналитика по расширенным данным требует отдельного запуска в новом окне или отдельного анализа.

При смешанных или непрочитанных источниках, которые нельзя уверенно привязать к окну, расчёт показывает неопределённость. Счётчики сверки относятся к физическим поколениям источника. Сырые строки и точные адреса в снимке отсутствуют. Исторический каталог назначений, для которого не сохранилась версия, не восстанавливается из изменяемого справочника.

### Актуальный запуск и покрытие журнала

Миграция `003_observation_review.sql` вводит `observation_windows.active_run_id` и `ingestion_coverage`. Агрегация сохраняет указатель и расчёт в одной транзакции. При возврате к уже вычисленному входу обновляется указатель, а прежний запуск переиспользуется. Отчёт и панель выбирают активный запуск, а после freeze — закреплённый `frozen_run_id`. Для существующей схемы выбирается последний завершённый расчёт. Новый вызов `aggregate` сверяет его с текущими входами.

Физическая сверка включает все строки поколения. Для снимка окна число принятых фактов ограничивается его областью. Чистое добавление чужих фактов в общий журнал не входит в SHA-256 окна. Брак и несогласованная сверка общего источника с неясной принадлежностью сохраняются в диагностике.

Таблица `ingestion_coverage` объединяет чистые опросы одной генерации и пути источника с разрывом до 15 секунд. Сохраняются границы наблюдавшихся периодов, а не отдельные строки для каждого опроса. Исторические сверки без данных о непрерывности дают метку времени проверки. Непокрытые участки графика остаются без подтверждённого счётчика.

### Атомарная подготовка окна и принадлежность повторов

Команды `prepare` и `import` в одной транзакции пишут каталог, снимок, версии реестра и знаменатель окна. Скачивание источников реестра при `--refresh-registry` происходит до захвата SQLite writer lock, а регистрация и активация входят в ту же транзакцию, что и окно. Конфликт существующего ID откатывает все записи этой операции. При первом импорте проверяется полная сетка из 243 страниц, включая 216 статей в 36 блоках и обязательные страницы каждого сайта.

Миграция `004_ingestion_duplicates.sql` добавляет `ingestion_duplicates`. Точный повтор хранит ID поколения и смещение строки, время HTTP-события, сайт, хост, эксперимент и снимок. Запись и физический счётчик обновляются в одной транзакции с курсором. Эта метаинформация сохраняет область повтора при ротации и удалении исходного факта с оперативного слоя. Сырые строки, IP и заголовки в журнал повторов не записываются.

Физические счётчики продолжают показывать все повторы. Снимок окна включает только точные повторы его событий. Разница между историческим физическим счётчиком и журналом точной принадлежности у релевантного источника показывается как `unattributedDuplicates` с неопределённостью полноты. Исторические счётчики сохраняются в миграции без искусственного распределения по окнам. Ранее сохранённые отчёты остаются прежними.
