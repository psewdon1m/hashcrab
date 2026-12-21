# Граница baseline MVP

**Версия** `baseline-mvp.v2`  
**Решение владельца от 16 декабря 2026 года** · [ADR-0006](adr/0006-single-domain.md)  
**Цель:** получить воспроизводимый dataset о crawler traffic без проверки полезной работы.

## Результат MVP

Платформа публикует три тематических сайта на поддоменах одного зарегистрированного домена. Она регистрирует запросы в Nginx, отделяет внутренний трафик, классифицирует агентов и строит воспроизводимый отчёт по обращениям к статьям.

Основная единица анализа:

```text
(provider_agent, page, observation_window)
```

HTTP request является исходным событием и диагностической единицей, но не основной единицей вывода.

## P0: входит в baseline

- один зарегистрированный домен и семь прямых поддоменов в [общей DNS-зоне](VPS_INFRASTRUCTURE.md);
- 3 статических контентных сайта;
- 216 экспериментальных и 243 индексируемых URL;
- Base, Machine и Gateway treatments;
- стратифицированная seeded randomization;
- immutable assignment manifest;
- immutable Day-0 content snapshot;
- SSR HTML, canonical, JSON-LD, sitemap, RSS, robots и server-rendered internal links;
- Markdown, JSON, Evidence и discovery surfaces согласно treatment;
- Nginx edge с request ID, route taxonomy, limits и JSONL logging;
- достоверный internal/test traffic marking;
- at-least-once ingestion в SQLite;
- duplicate detection и request-ID collision detection;
- encrypted exact-IP sidecar с 30-дневным retention;
- versioned HMAC endpoint fingerprints;
- provider/agent registry и append-only classification events;
- versioned aggregation и provider-page observations;
- experiment exposure events, связываемые через request ID;
- read-only Control API и dashboard;
- ingestion, storage, safety и system health;
- alert records и необязательный webhook adapter;
- backup, проверяемое восстановление и retention jobs;
- offline и remote search-discovery preflight;
- snapshot baseline report;
- нагрузочный и reconciliation тест минимум на 1 000 000 source events.

## P1: только после baseline

- JS/WASM capability experiment;
- one-time capability tokens;
- Shadow Gateway;
- расширенный Provider × Page explorer;
- автоматические factor experiments;
- write operations в Control Plane;
- расширенные роли Operator и Analyst.

## Не входит

- WebGPU как условие baseline;
- Work Broker;
- MiningAdapter;
- ledger, compute credits и content grants;
- `OFFER_OPTIONAL`, `REQUIRE_WORK` и `DENY`;
- выполнение произвольного кода;
- доказательство экономики C4C;
- причинные выводы из сравнения разных сайтов и выводы о переносимости между доменами;
- CMS или редактирование production-контента через dashboard.

## Инварианты

1. `ControlPlaneDown` не приводит к `SitesDown`.
2. Edge не присваивает crawler identity.
3. Internal traffic сохраняется, но никогда не входит в crawler-метрики.
4. Публичный клиент не может сам объявить себя internal без доверенной аутентификации.
5. Все timestamps записываются в UTC.
6. Assignment и content snapshot не изменяются после Day 0.
7. Aggregate не заменяет исходное событие внутри retention window.
8. Каждое изменение registry, classifier и aggregation имеет версию.
9. Safety intervention всегда наблюдаем и учитывается в отчёте.
10. Baseline не запускается до успешного restore test.

## Go/No-Go baseline

Эксперимент начинается только после выполнения всего [acceptance checklist](ACCEPTANCE_CHECKLIST.md).

Для `baseline-protocol.v2` действуют расчёт `aggregate.v2`, данные `baseline-observation.v3` и отчёт `baseline-report.v3`. Итог `SUFFICIENT` требует выполнения всех пяти условий.

| Код | Условие |
|---|---|
| `data_complete` | Расчёт зафиксирован, входы сверены, классификация завершена, необъяснённых потерь нет |
| `independent_providers` | Минимум 3 независимых подтверждённых провайдера |
| `observations` | Минимум 100 разных пар подтверждённый агент × статья |
| `reached_sites` | Минимум 2 из 3 тематических сайтов с квалифицированной выдачей статьи |
| `reached_articles` | Минимум 30 разных экспериментальных статей |

Сайт считается один раз по `siteId`. Достаточно HTML. Нулевое использование машинных форматов допустимо. Отчёт перечисляет все причины `INSUFFICIENT_DATA`. Исторические снимки сохраняют методику и версии своего расчёта.

Формулы и ход локальной проверки описаны в [руководстве этапа 1](stage-01/README.md).
