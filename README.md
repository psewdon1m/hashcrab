# HashCrab

HashCrab измеряет, какие статьи запрашивают поисковые AI-краулеры. Стенд публикует статические сайты, сопоставляет HTTP-запросы с реестром краулеров и показывает результаты в закрытой панели.

**Текущий профиль** — [`seo-geo-twins.v1`](config/lab.twins.yaml). [Локальная приёмка пройдена, 17 из 17](docs/reviews/stage-04/2026-12-17-coordinator-02/REVIEW.md). Статус развёртывания — `VPS_PENDING`. Публичное наблюдение ещё не началось.

## Что сравниваем

Для каждого из двух климатических сайтов генератор собирает одни и те же 72 статьи и 9 навигационных страниц. В каждой паре совпадает содержимое элемента `<body>`. У V1 есть дополнительные средства обнаружения и машинного доступа, у V0 сохранена минимальная HTML-версия.

За 28 суток для каждой версии считаем долю статей, которые хотя бы раз успешно получил подтверждённый поисковый AI-краулер. Основной результат — разность охвата V1 и V0 в процентных пунктах. Обращения к MCP, загрузки машинных форматов и данные об индексации учитываются отдельно. [Протокол измерения и критерии](docs/STAGE_04_SEO_GEO_TWINS.md).

| Поддомен | Назначение |
| --- | --- |
| `web` | Совместимость веб-технологий |
| `models` | Сравнение языковых моделей |
| `climate-a` | Климат США, V1. Метаданные, карты сайта, ленты, Markdown, JSON, Evidence, `llms.txt`, `/mcp` и поддержка IndexNow |
| `climate-b` | Климат США, V0. Контрольная версия |
| `agent-web`, `agent-models` | Машиночитаемые интерфейсы первых двух сайтов |
| `api` | Закрытая панель наблюдения и API управления |

Все семь имён относятся к одной DNS-зоне. В репозитории используется зарезервированный домен `hashcrab.example`.

## Быстрый старт

Для сборки и проверки статических сайтов нужны [Go 1.27.0](go.mod) и зависимости Go. Запускайте команды из корня проекта. Они создают новый локальный каталог, оставляют DNS и рабочие базы без изменений и не отправляют уведомлений IndexNow.

### Bash

```bash
set -e
cfg=config/lab.twins.yaml
out="$(mktemp -d)/sites"
go run -mod=readonly ./cmd/hashcrab hosts --config "$cfg" --json
go run -mod=readonly ./cmd/hashcrab generate --config "$cfg" --out "$out" > /dev/null
go run -mod=readonly ./cmd/hashcrab preflight --config "$cfg" --root "$out"
echo "$out"
```

### PowerShell

```powershell
$cfg = 'config/lab.twins.yaml'
$out = Join-Path ([IO.Path]::GetTempPath()) ('hashcrab-' + [guid]::NewGuid())
go run -mod=readonly ./cmd/hashcrab hosts --config $cfg --json
if ($LASTEXITCODE) { throw 'hosts failed' }
go run -mod=readonly ./cmd/hashcrab generate --config $cfg --out $out | Out-Null
if ($LASTEXITCODE) { throw 'generate failed' }
go run -mod=readonly ./cmd/hashcrab preflight --config $cfg --root $out
if ($LASTEXITCODE) { throw 'preflight failed' }
Write-Output $out
```

В выводе `hosts` должно быть четыре публичных сайта, два агентских хоста и один управляющий. Для текущего [корпуса](content/editorial/) и [плана сравнения](content/twins/twin-plan.json) успешный `preflight` возвращает следующие значения.

| Поле | Значение | Что проверяется |
| --- | ---: | --- |
| `sourceRecords` | 216 | Исходные статьи по трём направлениям |
| `articleInstances` | 288 | Публикации с учётом второй климатической копии |
| `html` | 324 | HTML-страницы вместе с навигацией |
| `identicalBodies` / `identicalArticles` | 81 / 72 | Пары страниц с одинаковым телом, в том числе статьи |
| `machineRepresentations` | 504 | Дополнительные представления материалов |
| `routes` | 855 | Маршруты выпуска |

## Тесты и приёмка

```sh
go test -mod=readonly -count=1 ./...
go vet -mod=readonly ./...
```

Для полной проверки S01–S17 дополнительно нужны Node.js 24, npm, Chromium и Docker. [Инструкция по повторению](docs/stage-04/RUNBOOK.md) описывает зависимости и команды. [CI](.github/workflows/ci.yml) выполняет проверку в Linux. Сводка полного прогона записывается в `summary.json`, результаты по критериям — в `checks.json`.

## Развёртывание

[Сценарий выпуска](.github/workflows/release.yml) по тегу `v*` готовит ZIP для Linux amd64, манифест и SHA-256. Стенд использует Nginx, systemd и SQLite. Для четырёх сайтов применяются [install-twins.sh](deploy/install-twins.sh) и [preflight-twins.sh](deploy/preflight-twins.sh). Скрипт `deploy/bootstrap.sh` относится к исходному профилю с тремя сайтами.

Перед установкой подготовьте отдельный YAML с рабочей зоной и датой публикации, TLS для семи имён и файл `/etc/hashcrab/twins-secrets.env` на сервере. Режим `--stage` предназначен для проверки установки в новом каталоге. Включение служб, открытие окна наблюдения и отправка IndexNow выполняются раздельно по [порядку допуска](docs/STAGE_04_SEO_GEO_TWINS.md#9-допуск-на-vps-и-календарь).

## Где искать детали

- [Документация и решения по этапам](docs/README.md)
- [CLI и границы команд](docs/CLI_REFERENCE.md) и [команды профиля этапа 4](docs/stage-04/RUNBOOK.md)
- [Безопасность и хранение данных](docs/SECURITY_PRIVACY.md)
- [Результаты репетиции установки и оставшиеся задачи](docs/reviews/deployment/2026-12-21-readiness.md)

Локальные журналы чатов в `.history/`, импортированные вложения, данные сервера, рабочие базы и секреты исключены из Git. Для локальных настроек используйте файлы `*.local.yaml`. В репозитории сохраняются общие конфигурации, тестовые данные и отчёты о приёмке.

## Выпуск и развёртывание

Стабильный выпуск нового профиля использует два образа OCI по digest и хостовый Nginx. Установка закрыта по умолчанию. Внешнюю выдачу открывает отдельная команда с подтверждённым допуском и закреплённым реестром. [Инструкция установки, допуска и отката](docs/stage-05/RUNBOOK.md) и [критерии этапа 5](docs/STAGE_05_RELEASE_AND_DEPLOYMENT.md).
