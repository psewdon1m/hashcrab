# Implementation baseline before development

**Recorded:** 2026-08-19  
**Workspace:** `C:/.projects/hashcrab`

## Existing state

- Git repository отсутствовал; инициализирован перед application code.
- Исходный код, dependencies, migrations, tests, CI и deployment отсутствовали.
- Production runtime и существующий UI отсутствовали.
- В `docs` находились два product documents.
- В `.docs` находились общие нормативные specifications по UI, observability, backup, deployment, CI и SEO/GEO.

## Existing behavior

Отсутствует. Поэтому нет compatibility migration или пользовательских данных, которые необходимо сохранять.

## Security baseline

Нет credentials, secret files, database или deployed services. Новая реализация обязана начать с закрытых defaults и explicit environment validation.

## Persistence baseline

Нет schema и authoritative records. Первая migration становится schema generation 1.

## UI baseline

Нет визуального интерфейса для сохранения. Control Plane реализуется по применимым правилам Part I. Canvas и graph sections неприменимы.

## Public rendering baseline

Нет public artifacts. Corpus compiler является единственным source of truth для HTML, sitemap, feed, robots, machine representations и hashes.

## Known gaps before code

- отсутствует toolchain;
- отсутствуют реальные доменные имена и DNS credentials;
- отсутствует VPS/runtime для production verification;
- отсутствуют Search Console/Bing operator accounts;
- отсутствуют внешние authoritative bot registry snapshots;
- отсутствует редакционный corpus, поэтому initial implementation использует deterministic baseline seed content, заменяемый до Day-0 freeze.

Последний пункт не разрешает запуск реального baseline на непроверенном тексте: content quality остаётся отдельным Day-0 gate.

