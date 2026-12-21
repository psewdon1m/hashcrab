# CLI reference

Единый бинарник `hashcrab` используется и оператором, и systemd. Все команды принимают
`--config`; production-файл по умолчанию находится в `/etc/hashcrab/lab.yaml`.

| Команда | Назначение |
|---|---|
| `hosts` | Проверить конфигурацию и вывести семь хостов одной DNS-зоны. Обычный профиль выдаёт 3+3+1, этап 4 выдаёт 4+2+1. `--role` со значением `public`, `agent` или `control` фильтрует по роли, `--profile` выводит идентификатор профиля. Сеть и база для команды не нужны |
| `prepare` | generate → offline preflight → migrate/import → registry seed/optional refresh → window snapshot |
| `generate` | создать новый immutable static release; существующий каталог не перезаписывается |
| `preflight` | проверить manifest, hashes, 243/216 pages, баланс 72/72/72, HTML/discovery/machine contracts |
| `content-check` | проверить режим, записи, источники, редакции и похожесть статей. `--report` сохраняет JSON. Ошибка проверки возвращает ненулевой код |
| `hosts --json` | Вывести явные роли, хосты, сайты и варианты при заданном профиле |
| `twins-import`, `twins-metric` | Импортировать проверенный снимок в локальное окно и получить отчёт в JSON или CSV |
| `twins-admit`, `twins-open`, `twins-invalidate`, `twins-freeze` | Допуск, общий переход в наблюдение, отметка инцидента и фиксация итогового хеша |
| `twins-layout` | Подготовить конфигурацию установленного профиля с путями внутри указанного префикса |
| `twins-reader`, `twins-nginx` | Отдельный публичный процесс чтения и генерация конфигурации HTTPS |
| `twins-diff` | Сравнить выпуск и кандидат по хостам, вывести изменённый контракт и SHA-256 для проверки перехода |
| `twins-indexnow`, `twins-external-import`, `twins-external-fetch` | Очередь уведомлений, импорт нормализованных наблюдений и операторское чтение Google Search Console |
| `migrate` | применить embedded SQLite migrations |
| `import` | импортировать corpus manifest и подготовить denominator/window |
| `registry-update` | скачать official feeds и создать immutable candidate; `--activate` требуется явно |
| `ingest` | обработать JSONL; `--all-files` сначала дочитывает uncompressed rotations |
| `classify` | классифицировать pending facts по активному registry snapshot |
| `aggregate` | атомарно построить provider-page read model; одинаковый watermark идемпотентен |
| `freeze` | закрыть observation window для immutable report |
| `report` | preview либо `--persist` после freeze |
| `monitor` | проверить public/discovery/agent/TLS, reconciliation, dead letters, ingestion lag и backup freshness; обновить alerts |
| `safety` | оценить disk thresholds и атомарно обновить Nginx safety include |
| `backup` | создать ZIP snapshot и немедленно проверить его |
| `verify-backup` | проверить allowlist, bounds, member sizes и SHA-256 |
| `restore` | восстановить только в новый path, проверить schema/counts/SQLite integrity |
| `retention` | удалить expired private/DNS cache, архивировать sanitized facts, очистить rotations/audit |
| `serve` | запустить private Control Plane на loopback |
| `stress` | reconciliation harness; default — 1 000 000 core events |
| `hash-password` | получить bcrypt hash из stdin без echo/process-argument leakage |

Пример локальной подготовки:

```powershell
go run ./cmd/hashcrab prepare --config config/lab.yaml --root dist
go run ./cmd/hashcrab stress --events 1000000 --chunk 10000
```

Редакционный выпуск использует `config/lab.editorial.yaml`. Команды `generate` и `preflight` проверяют редакционные входы при каждом вызове. В режиме `fixture` отчёт помечен `publishable=false`. Для импорта готовой сборки команда `prepare --generate=false` сохраняет файлы выпуска. Порядок полной локальной проверки описан в [инструкции этапа 3](stage-03/README.md).

Production secret contract:

```text
HASHCRAB_ENCRYPTION_KEY          base64, ровно 32 bytes
HASHCRAB_FINGERPRINT_KEY         base64, минимум 32 bytes
HASHCRAB_PREVIOUS_FINGERPRINT_KEY optional base64 bridge key
HASHCRAB_SESSION_KEY             base64, минимум 32 bytes
HASHCRAB_OWNER_PASSWORD_HASH     bcrypt
HASHCRAB_READONLY_PASSWORD_HASH  bcrypt
HASHCRAB_INTERNAL_TOKEN          64 lowercase hex characters
```

Секреты не передаются через CLI flags и не входят в backup/export/report.
