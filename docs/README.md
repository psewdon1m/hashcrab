# Документация HashCrab C4C Lab

Этот каталог содержит нормативную документацию `baseline-mvp.v2`. Для первого наблюдения принят [один зарегистрированный домен с семью поддоменами](adr/0006-single-domain.md). Исходное ТЗ остаётся концептуальным источником.

## Этапы владельца · 16 декабря 2026 года

| Этап | Статус и документ |
|---|---|
| 1 · Измерения и дашборд | **PASS, закрыт локально.** [Приёмка M01–M13, 13/13](reviews/stage-01/2026-12-16/acceptance/REVIEW.md) · [ТЗ](STAGE_01_MEASUREMENTS_AND_DASHBOARD.md) |
| 2 · Три направления | **PASS, закрыт**. [Решение владельца](STAGE_02_DIRECTIONS.md) и [данные для сборки](stage-02/directions.json). Сайты A, B, C посвящены веб-технологиям, сравнению языковых моделей и климату США соответственно |
| 3 · Контент и статические сайты | **PASS, закрыт локально.** [Приёмка editorial-content.v3, 21/21](reviews/stage-03/2026-12-16/acceptance/REVIEW.md) · [ТЗ](STAGE_03_CONTENT_CORPUS.md) |

После [приёмки исходного снимка](reviews/stage-03/2026-12-16/acceptance/measurements.json) выполнена [проверка выпуска для одного домена](reviews/single-domain/2026-12-16/REVIEW.md). Совместный прогон M12 прошёл 11/11 на `editorial-content.v3-single-domain`. Для этого профиля действуют [памятка по VPS](VPS_INFRASTRUCTURE.md) и [чек-лист](ACCEPTANCE_CHECKLIST.md). Нумерация выше относится к поручениям владельца.

## Этап 4 · Сравнение SEO/GEO · 17 декабря 2026 года

**PASS, закрыт локально.** [Независимая повторная аттестация S01–S17, 17/17](reviews/stage-04/2026-12-17-coordinator-02/REVIEW.md). Профиль `seo-geo-twins.v1` сохраняет три направления на четырёх сайтах. У двух климатических сайтов совпадает тело каждой страницы и различается набор SEO/GEO. [ТЗ и критерии](STAGE_04_SEO_GEO_TWINS.md), [локальный отчёт dev](stage-04/ACCEPTANCE.md), [инструкция](stage-04/RUNBOOK.md), [матрица применимости](stage-04/APPLICABILITY.md). Статус `VPS_PENDING`. Развёртывание и открытие окна требуют отдельного допуска.

## Нормативные документы

1. [Граница baseline MVP](BASELINE_MVP_SCOPE.md) — что входит и не входит в первую версию.
2. [Архитектура](ARCHITECTURE.md) — компоненты, потоки данных и отказоустойчивость.
3. [Модель событий](EVENT_MODEL.md) — физический raw log, логические события, идентификаторы и время.
4. [Модель данных](DATA_MODEL.md) — таблицы, версии, retention и аналитические snapshot.
5. [Безопасность и приватность](SECURITY_PRIVACY.md) — IP, ключи, internal traffic, dashboard и удаление данных.
6. [Стратегия тестирования](TEST_STRATEGY.md) — unit, integration, reconciliation, load и restore tests.
7. [Baseline runbook](BASELINE_RUNBOOK.md) — подготовка, Day 0, ежедневные операции и Day 28.
8. [План разработки](DEVELOPMENT_PLAN.md) — порядок реализации и контрольные точки.
9. [Acceptance checklist](ACCEPTANCE_CHECKLIST.md) — единственный список допуска к baseline.
10. [ADR](adr/README.md) — принятые архитектурные решения.
11. [Applicability matrix](APPLICABILITY_MATRIX.md) — применимость общих спецификаций из `.docs`.
12. [Implementation baseline](IMPLEMENTATION_BASELINE.md) — исходное состояние проекта до кода.
13. [Material divergences](MATERIAL_DIVERGENCES.md) — явные исключения и решения оператора.
14. [CLI reference](CLI_REFERENCE.md) — команды единого бинарника и их границы.
15. [Deployment](DEPLOYMENT.md) — bootstrap, TLS, systemd, preflight и Day 0.
16. [Provider registry](PROVIDER_REGISTRY.md) — официальные CIDR feeds, DNS verification и immutable snapshots.
17. [Verification report](VERIFICATION_REPORT.md) — выполненные тесты и оставшиеся environment gates.

## Приоритет источников

При противоречии используется следующий порядок:

1. acceptance checklist;
2. ADR;
3. event/data contracts;
4. baseline scope и architecture;
5. исходное техническое задание.

Изменение нормативного контракта после Day 0 требует новой версии эксперимента либо зарегистрированного protocol deviation.
