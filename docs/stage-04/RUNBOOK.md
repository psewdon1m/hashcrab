# Локальная проверка и подготовка запуска

## Повторение

Нужны Go 1.27, Node.js 24, Docker с локальным `nginx:1.28-alpine`, Chromium и установленные зависимости из lock-файла. Подготовить Go и npm зависимости заранее, затем использовать локальные адреса. При системной установке Chromium указать `HASHCRAB_CHROMIUM` с абсолютным путём к бинарнику. Команды выполняются из корня проекта в новую папку.

```bash
npm ci --ignore-scripts --no-audit --no-fund --prefix tests/stage04/mcp
go test -mod=readonly -count=1 ./...
go vet -mod=readonly ./...
go test -race -mod=readonly -count=1 ./...
out="$(mktemp -d)/acceptance"
go run -mod=readonly ./cmd/stage04-check --config config/lab.twins.yaml --out "$out"
(cd "$out" && sha256sum --check SHA256SUMS)
```

`stage04-check` возвращает ненулевой код при открытых критериях. Контрольные артефакты и причины сохраняются в `checks.json` и `summary.json`. Прогон использует две зарезервированные зоны, собственные процессы и временные базы. Nginx и тестовый приёмник доступны на loopback. Прежние сценарии можно повторить отдельно.

```bash
go run -mod=readonly ./cmd/stage01-check --out "$(mktemp -d)/stage01" --load
go run -mod=readonly ./cmd/stage03-check --out "$(mktemp -d)/stage03"
go run -mod=readonly ./cmd/hashcrab stress --events 1000000
```

## Границы локальных команд

| Действие | Ожидаемый результат | Когда остановиться |
| --- | --- | --- |
| `hashcrab hosts --config config/lab.twins.yaml --json` | Четыре публичных хоста, два агента и контроль. `--role public`, `--role agent` и `--role control` возвращают отдельные списки. | Любой неподтверждённый хост, другая зона или повтор роли. |
| `bash deploy/install-twins.sh --stage REVIEWED_YAML NEW_PREFIX CERTIFICATE TLS_KEY PORT [INDEX_KEY_FILE]` | Из распакованного Linux-архива собрать и проверить выпуск, записать списки 4+2+1, подготовить Nginx и отдельную SQLite в новом префиксе. | При ошибке упаковки, проверки ролей или выпуска. |
| `hashcrab generate` и `hashcrab preflight` с тем же профилем и явным новым `--out` или `--root` | 324 HTML, 504 дополнительных представления, 81/72 равных пар, 270 фрагментов. | Расхождение тела, входов, инвентаря или хеша. |
| `hashcrab twins-reader --config … --root …` | Отдельный процесс с опубликованным каталогом V1 и TLS через Nginx. | Процесс не готов, каталог не сходится или маршрут доступен с V0. |
| `hashcrab twins-nginx --config … --root … --document-root … --certificate … --private-key …` | Полная конфигурация Nginx, проверяемая `nginx -t -c …`. | Нарушение SAN, SNI, Host или закрытых путей. |
| `hashcrab twins-import --config … --root … --window local-test` | Транзакционный локальный импорт в отдельную SQLite. Статус `LOCAL_PLANNED`. | Иной снимок, версия реестра или конфликт существующего окна. |
| `hashcrab twins-metric --config … --window local-test --format json` | Отчёт той же формулы, что в API панели. Доступен `--format csv`. | Признак `INVALID` или деградация происхождения событий. |
| `hashcrab twins-indexnow --config … --window local-test --mode dry-run --receiver http://127.0.0.1:<port>/indexnow --seed` | Один локальный пакет из 81 URL. Синтетический ключ берётся из `HASHCRAB_INDEXNOW_TEST_KEY`. | Любой адрес за пределами loopback или отличающийся пакет. По умолчанию `off`. |
| `hashcrab twins-external-import --config … --window local-test --input observation.json` | SHA-256 импортированного нормализованного снимка `twins-external.v1`. | Неизвестный источник, неверный период либо URL вне 144 статей. |

Параметры публичного читателя в тестовой конфигурации — тело 16 КиБ, до 12 параллельных запросов, 60 запросов в секунду на процесс и тайм-аут 2 секунды. Поиск принимает до 256 байт. Максимум 36 результатов на ответ. Серверные запросы возможны без Origin, браузерные разрешены с собственного origin. Доступ к панели использует отдельную аутентификацию. Для фоновой службы на Linux нужен отдельный непривилегированный UID и доступ только на чтение к проверенному выпуску. Ключи, SQLite и необработанный журнал монтируются только службам, которым они нужны.

В профиле 4+2+1 предусмотрены [отдельные службы systemd](../../deploy/twins-systemd/) и [политика ротации](../../deploy/logrotate/hashcrab-twins). `twins-layout --prefix` описывает стандартные пути выпуска, конфигурации, базы и двух журналов. В `twins-nginx` их можно задать явно через `--raw-log` и `--ops-log`. Импорт получает только `edge.ndjson` и его ротации. Запросы панели и отказы по Host/SNI попадают в отдельный `twins-operations.ndjson`. Для проверки маршрутов отдельная локальная редакция использует `twins.legacy_routes`. `previous_path` с действующим `target_path` получает 308, снятый адрес получает 410. Указанный `previous_id` недоступен как машинное представление. Начальный снимок опыта использует пустой список старых маршрутов.

Окно проходит через `twins-import`, `twins-admit --evidence`, `twins-open --approval` и `twins-freeze`. Документ допуска содержит `manifestHash`, `mode`, `checkedAt`, упорядоченный массив `hosts` и подтверждения `tls`, `intake`, `isolation`, `barrier`. `twins-open` принимает SHA-256 из `twins-admit` и открывает обе стороны одним переходом. Для локального сценария `mode=local` и `--fixture-at` с UTC-временем разрешены только в зарезервированных зонах. `twins-invalidate --reason` сохраняет инцидент. Команда `twins-freeze` принимает только завершившееся окно со статусом `OBSERVING` и сверенными фактами. Повтор возвращает сохранённый хеш. Для `twins-indexnow --mode live` также требуются утверждённый SHA-256 манифеста, свежий внешний реестр и проверка ключевого файла V1 по TLS. Рабочий ключ читается из `HASHCRAB_INDEXNOW_KEY`. Локальный запуск использует `dry-run` и сохраняет отдельное состояние очереди.

MCP использует ревизию 2026-07-28 и JSON-RPC через Streamable HTTP, без сессии. В CI версия клиента закреплена как `@modelcontextprotocol/client@2.5.0`. Поля доказательства включают редакцию, якорь с URL, дату данных, хеши и исходное значение. [Обнаружение](https://modelcontextprotocol.io/specification/2026-07-28/server/discover), [транспорт](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http), [IndexNow](https://www.indexnow.org/documentation).

URL Inspection импортируется как внешнее чтение состояния индекса. При операторском доступе `twins-external-fetch --window … --source … --from YYYY-MM-DD --until YYYY-MM-DD --timezone … --properties … --quota …` читает один из источников `google-inspection`, `google-search` или `google-generative`. JSON свойств сопоставляет два климатических хоста с подтверждёнными свойствами. Токен читается из `HASHCRAB_GOOGLE_ACCESS_TOKEN`. Повтор URL Inspection пропускает уже сохранённые результаты. Локальная приёмка проверяет этот контракт на имитаторе. Выгрузку Google Search и видов `generativeAi` хранить раздельно. Bing AI можно импортировать как данные сайта, если URL в выгрузке отсутствуют. В `twins-external.v1` указать `source`, `state`, `scope`, `receivedAt`, `periodFrom`, `periodUntil`, `timezone` и `rows`. Пустой доступный набор, задержка, квота и ошибка прав имеют разные статусы. [URL Inspection](https://developers.google.com/webmaster-tools/v1/urlInspection.index/UrlInspectionResult), [Google generative AI](https://developers.google.com/search/blog/2026/12/search-console-api-ai-platforms), [Bing AI Performance](https://blogs.bing.com/webmaster/2026/2/Introducing-AI-Performance-in-Bing-Webmaster-Tools-Public-Preview/).

| Срок от T0 | Снимок внешних источников |
| --- | --- |
| D3, D7, D14 | Записать проверки обеих версий и доступные отчёты за уже прошедшую часть окна. Для неполной выгрузки сохранить причину и возобновить её в пределах квоты. |
| D28 | Записать доступные внешние данные до конца окна и вместе с ними статус каждого источника. |
| D35 | Дочитать запоздавшие внешние данные за исходный период. Время получения на D35 сохранить отдельно от периода источника и хеша закрытого HTTP-отчёта. |

## Шлюз VPS и откат

Текущий статус — `VPS_PENDING`. До выдачи ресурсов и отдельного распоряжения владельца применимы только локальные команды выше.

1. На закрытом стенде подтвердить семь SAN, пробный вывод `hosts --json`, часы UTC, историю имён и права на внешние источники. Не продолжать при несовпадении зоны, источника либо доступности двух копий.
2. Повторить длительный тест нагрузки, задержек и восстановления с изолированной базой. Незавершённые S01–S17 блокируют переход к `READY_FOR_DAY_0`.
3. Подготовить пару с рабочей датой и одновременно проверить её хеши. Для локального переключения одинакового набора маршрутов можно использовать `bash deploy/twins-switch.sh HASHCRAB CONFIG RELEASE_ROOT RELEASE CURRENT`. Команда `twins-diff --current CURRENT --candidate RELEASE --config CONFIG` выводит изменённые маршруты по хостам, профили выдачи и SHA-256 сравнения. Для изменившегося выпуска передать проверенный SHA-256 шестым аргументом команды переключения. Успех подтверждает `readlink CURRENT`. Для отката сравнить текущий выпуск с прежним согласованным снимком, переключить его тем же порядком и обновить процесс чтения. При изменении маршрутов отдельно готовится и проверяется соответствующая конфигурация Nginx.
4. Перед `OBSERVING` зафиксировать общий T0, политику, реестр, формулу и доступность двойников, затем использовать единый барьер. Раздельное открытие останавливает запуск. Отправку может разрешить владелец после проверок владения, TLS, ключа, списка URL и окна.
5. Перед `CLOSED` сверить события до исключительной границы T0 + 28 суток и сохранить итоговый хеш. Дочитывание внешних данных на D35 проводится отдельно. При существенной аварии отчёт сохраняет `INVALID`, старые данные и протокол отката.

Режим `install-twins.sh --enable`, подтверждения `mode=live`, открытие рабочего окна и реальная отправка IndexNow выполняются по отдельному поручению после независимого допуска. Установка служб требует выделенного `/srv/hashcrab/twins`, недоступного посторонним файла `/etc/hashcrab/twins-secrets.env` и свободных слушателей. Локальный прогон использует `--stage`, модель времени и `dry-run`.

