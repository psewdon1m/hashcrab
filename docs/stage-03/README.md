# Этап 3 · Редакционный корпус

Редакционный выпуск использует три англоязычных сайта и решение directions-2026-12-16-v1. В каждой из 12 тем по 18 статей. Решение, нормализованные данные и принятые записи находятся в [content/editorial](../../content/editorial). [Приёмка](ACCEPTANCE.md) связывает результаты с конкретным снимком.

## Полная локальная проверка

Для [одного домена](../adr/0006-single-domain.md) используется снимок `editorial-content.v3-single-domain`. При проверке второй конфигурации меняется общий родитель всех семи имён. Проверка перед публикацией должна повторяться на реальном домене после замены `hashcrab.example`.

Нужны Go 1.27.0, Node.js 24 и запущенный Docker с локальным образом Nginx. При первом запуске подготовьте образ командой Docker pull nginx:1.28-alpine. При отсутствии Go в PATH используйте полный путь к Go.

```powershell
$go = 'C:\.tools\go1.27.0\go\bin\go.exe'
$work = Join-Path ([IO.Path]::GetTempPath()) ('hashcrab-stage03-' + [guid]::NewGuid())
& $go run ./cmd/stage03-check --config config/lab.editorial.yaml --out $work
```

В новом каталоге появятся две эквивалентные сборки release-a и release-b, отчёт качества, независимая сверка, локальный ZIP, результаты повторного импорта и очищенные примеры событий Nginx. Проверка запускает временный контейнер на свободном loopback-порту. Локальные runtime и dist не используются.

Для просмотра запустите локальный сервер. В терминале появятся три адреса, по одному на сайт.

```powershell
node content/scripts/serve-preview.cjs (Join-Path $work 'release-a')
```

Для повторной автоматической проверки в браузере используйте Playwright Core 1.57.0 и установленный Edge или Chromium. Путь к модулю можно получить после установки в отдельный временный каталог. Скриншоты и машинный отчёт пишутся в указанный каталог.

```powershell
npm install --prefix "$work/browser-tools" --ignore-scripts --no-audit --no-fund playwright-core@1.57.0
$edge = 'C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe'
node content/scripts/review-browser.cjs "$work/release-a" "$work/browser" "$work/browser-tools/node_modules/playwright-core" $edge
```

## Записи, источники и проверка

- [Схема статьи](../../schemas/editorial-article.v1.schema.json) задаёт ID, путь, ответ, разделы, таблицы, утверждения и редакцию. Команда full проверяет черновики независимым расчётом и записывает records.json и review-receipts.json только после успешной сверки. Обе редакции входов нужны для редакционного выпуска. В content-check и generate Go проверяет версию правил, хеш текста, хеш процитированных фактов, принятый ответ и его ограничения. Один раздел содержит 18 статей.
- На сайте B сверка v3 разбирает утверждения из готовых ответов и таблиц без подключения к модулям, которые формируют фразы. Обновление сценария, подписи единиц или формулировки вывода повторно проходит независимый разбор. [Повторная сдача v3](REWORK-V3.md)
- [Схема источника](../../schemas/editorial-source.v1.schema.json) требует издателя, ссылку, версию, дату получения, условия использования и SHA-256 нормализованных фактов. originalHash относится к байтам документа Markdown поставщика, station CSV или data.json MDN. Даты получения отражают локальные загрузки, asOf задаёт дату фактического среза, planned_published_at задаёт тестовую дату публикации.
- Для эксперимента балл сложности равен числу слов в ответе, ограничениях и текстах разделов плюс 25 за раздел, 40 за таблицу и 15 за уникальный первичный источник. Порядок внутри раздела определяется баллом, затем ID. Каждые шесть последовательных записей составляют блок. Действующий Assign использует неизменённый seed и даёт по две статьи Base, Machine и Gateway на блок.
- Порог разбора близких пар — 0,75 по любой из четырёх оценок Jaccard. Для текста и маскированного текста используются пятисловные последовательности. Для вопроса и таблицы используются трёхсловные. По максимуму этих же четырёх оценок выбирается ближайший сосед. Дубликаты блокируют выпуск. Решение по паре хранит first, second, firstHash, secondHash, reason и scores по порядку текст, маскированный текст, вопрос, таблица. Изменение редакции или оценки делает прежнее решение недействительным.
- Правила выбора 36 углублённых проверок фиксированы. В блоке берётся минимальный SHA-256 от ключа hashcrab-stage03-deep-review-v1, символа / и ID статьи. Пакет при выборе не учитывается.
- content-check, generate и preflight работают по зафиксированным файлам без сетевого доступа. Реестр release-index.json и проверка фактических файлов связывают режим выпуска, supporting files и обе копии манифеста с manifestHash. Файл реестра находится над публичными каталогами.

```powershell
node content/scripts/prepare.cjs pilot content/editorial "$work/pilot"
node content/scripts/prepare.cjs full content/editorial "$work/recomputed"
node content/scripts/prepare.cjs verify content/editorial "$work/editorial-review"
node content/scripts/review-negative.cjs content/editorial
node content/scripts/template-regression.cjs content/editorial "$work/template-regressions-repeat.json"
node content/scripts/regression-cli.cjs "$work/hashcrab.exe" config/lab.editorial.yaml content/editorial "$work/regression-gates-manual.json"
```

Для воспроизводимой сборки достаточно нормализованных данных. Первичный материал обновляется отдельным действием. Для повторной проверки извлечения подготовьте временный каталог с распакованным MDN BCD 8.1.13, архивом bcd.tgz, указанными в источниках CSV NOAA и официальными страницами Anthropic в Markdown. Команда freeze-source создаёт новый sources.json с хешами. Не переносите временные загрузки в публичные каталоги. Если байты первичных документов изменились, сопоставьте снимки и повторите все редакционные проверки до обновления выпуска.

Перед Day 0 замените .example и тестовую дату, проверьте актуальность изменяемых фактов, пересоберите статические файлы и пройдите общую приёмку на целевом VPS. Режим C4C остаётся OFF.
