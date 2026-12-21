# Этап 4. Повторная локальная приёмка

17 декабря 2026, 15:02 Стамбул. **17 PASS, 0 FAIL, 0 BLOCKED.** Единый прогон вернул код 0. Готово к повторной независимой аттестации. Допуск VPS сохраняет статус `VPS_PENDING`. [Независимая аттестация № 1](../2026-12-17-coordinator-01/REVIEW.md), [Журнал исполнителя](../../../../.history/2026-12-16-hashcrab-dev-measurements-and-dashboard.md).

Манифест `898e023815b2efcebb95219d3decd3eecf95e99de73370172f90dcf60bfeaaf5`. SHA-256 локального Linux-архива `93d5fdf5f3b0b3d0e3544fde782c2bcf4c7d661c054acf8f17cf7d753d049a00`. Полная сверка включила 7 742 файлов, SHA-256 списка `79c2eb187ec6a85df1fe4ae15d9d26bf29ad1e6b100f1923f33ff27abf6cc268`. Архив и крупные каталоги воспроизводятся командой ниже. [Хеши](full-run-integrity.json), [Автоматическая таблица](checks.json).

Для обеих зон поток наблюдений содержал 4 019 и 2 783 событий. Приняты и классифицированы все, включая 445 и 444 ответов 404. В каждой зоне ровно один операционный 200 и один 421. Обе дали `OBSERVED` и `INSUFFICIENT_DATA` с Δ 0. Перезапуск не изменил поколение событий. [Основная зона](http-primary.json), [Вторая зона](http-alternate.json).

Штатный прогон обработал 1 000 000 входных событий, 104 файлов и 100 дублей. Зарегистрирована 1 преднамеренная коллизия. Расхождений 0, целостность SQLite `ok`. [Сверка нагрузки](stress.json).

Браузер собрал 720 холодных загрузок и 360/360 наблюдений LCP у V0/V1. p75 TTFB 35,1/35,1 мс, LCP 180/180 мс, CLS 0/0. p75 размера HTML 8 682/12 342 байт.

У каждой версии измерены 72 head. p75 размера 234/3 889 байт, разбора через DOMParser 0,104/0,263 мс. Это лабораторные затраты с замедлением CPU 4×. [Значения](browser-pair.json), [Выборка](browser-loads.json).

Старый независимый пробник при прямой передаче искусственной строки панели в публичный импорт по-прежнему получает `MISSING_FIELD: siteId`. Это проверка сохранения границы публичного формата. Штатные панель и 421 проходят по отдельному потоку Nginx. [Исходная форма пробника](coordinator-probe.json), [Два реальных потока](http-primary.json).

| ID | Критерий | Статус | Проверено |
| --- | --- | --- | --- |
| S01 | Регрессия | PASS | Прежний SHA-256 и объёмы 243 HTML, 216 статей и 675 представлений. Распределение 72/72/72, M12 11/11, проверки исторических отчётов и этапа 3. [baseline.json](baseline.json), [baseline-history.txt](baseline-history.txt), [stage01/result.json](stage01/result.json), [stage03/result.json](stage03/result.json) |
| S02 | Установка | PASS | Изолированная установка из архива без сети, роли 4+2+1 и проверка TLS/SNI/Host в двух зонах. Отказ при порче кандидата сохранил активную ссылку. [linux-archive.json](linux-archive.json), [http-primary.json](http-primary.json), [http-alternate.json](http-alternate.json) |
| S03 | Детерминизм | PASS | Два независимых выпуска и архив дали один манифест. Повтор сохраняет 72 связи, несовместимая запись отклоняется при импорте, расчёте и фиксации. [determinism.json](determinism.json), [linux-archive.json](linux-archive.json), [twins-tests.txt](twins-tests.txt), [coordinator-probe.json](coordinator-probe.json) |
| S04 | Равенство | PASS | 81/81 тела совпали, 72/72 статьи сверены с эталоном. Изменившийся кандидат остался заблокирован до предъявления SHA-256 сверки маршрутов по хостам. [manifest-verification.json](manifest-verification.json), [pair-differences.json](pair-differences.json), [release-comparison.json](release-comparison.json), [http-primary.json](http-primary.json) |
| S05 | Выдача | PASS | 855 маршрутов и условных GET, 846 сжатых ответов, 324 перенаправления и отказ при неверном Host или SNI в каждой зоне. [http-primary.json](http-primary.json), [http-alternate.json](http-alternate.json) |
| S06 | Контрольная версия | PASS | 81 минимальный head, 442 отрицательных запроса V0 на зону, общий граф ссылок и видимый текст без JavaScript. [manifest-verification.json](manifest-verification.json), [http-primary.json](http-primary.json), [http-alternate.json](http-alternate.json), [browser-pair.json](browser-pair.json) |
| S07 | SEO | PASS | 72/72 описаний V1 основаны на ответе и согласованы с OG, JSON-LD и RSS. Независимый пробник нашёл 0 совпадений title и description. Перенос и снятие URL дали 10 ожидаемых ответов. [coordinator-probe.json](coordinator-probe.json), [twins-tests.txt](twins-tests.txt), [http-alternate.json](http-alternate.json) |
| S08 | GEO | PASS | 72 статьи и 4 раздела в llms.txt, все ссылки на правила. 270 фрагментов и 72/72 ответа с источниками через каждый из четырёх способов извлечения. [coordinator-probe.json](coordinator-probe.json), [mcp.json](mcp.json), [twins-tests.txt](twins-tests.txt) |
| S09 | MCP | PASS | SDK 2.5.0 через HTTPS прочитал 72 публикации, 270 фрагментов и 345 ресурсов. Проверены оба списка с неверным limit, два снятых ID, лимитер, восстановление и статическая выдача после остановки ридера. [mcp.json](mcp.json), [mcp-boundaries.json](mcp-boundaries.json), [coordinator-probe.json](coordinator-probe.json), [http-primary.json](http-primary.json) |
| S10 | IndexNow | PASS | Off, локальный пакет 81, идемпотентность, отказы, повторы и снятие URL. Независимый тест подтвердил ожидание 86 401 с. После рестарта 81 неопределённая запись сохранена для разбора без повторной доставки. Проверена тревога и её закрытие. [coordinator-overlay.txt](coordinator-overlay.txt), [twins-tests.txt](twins-tests.txt), [http-primary.json](http-primary.json) |
| S11 | Атрибуция | PASS | Запрос панели 200 и отказ 421 в отдельном операционном потоке. Две зоны прошли Nginx → приём → классификацию → отчёт с нулём неожиданных отказов и Δ 0. Проверены границы, качество и штатный допуск окна. [http-primary.json](http-primary.json), [http-alternate.json](http-alternate.json), [twins-tests.txt](twins-tests.txt) |
| S12 | Математика | PASS | 14/14 контрольных случаев. Изменение Δ до 0,00 и 16,67 п. п. при раздельном исключении OpenAI и Perplexity. Формы CLI, CSV и панель сверены. [twins-tests.txt](twins-tests.txt), [coordinator-overlay.txt](coordinator-overlay.txt) |
| S13 | Внешние источники | PASS | Старый период отклоняется. Проверены квота и возобновление обхода 144 URL, локальный календарь, D35, раздельные источники и частичные данные. Сводка Bing уровня сайта остаётся сводкой сайта. [coordinator-probe.json](coordinator-probe.json), [twins-tests.txt](twins-tests.txt), [panel-closed.png](panel-closed.png) |
| S14 | Панель | PASS | Chromium 390/1440, Owner/ReadOnly, 401, 72 строки CSV, фильтры и сортировка, ссылки пары, клавиатура, пустое и закрытое окно, просроченный частичный источник. [panel.json](panel.json), [panel-1440.png](panel-1440.png), [panel-390.png](panel-390.png), [panel-closed.png](panel-closed.png), [pair-v0.png](pair-v0.png), [pair-v1.png](pair-v1.png) |
| S15 | Приватность | PASS | Маркеры проверены на HTTPS и в журнале ридера. Отказ публичного импорта виден с обезличенной ошибкой. Сроки хранения, запреты V0, закрытые роли и содержимое архива проверены. [http-primary.json](http-primary.json), [http-alternate.json](http-alternate.json), [archive-privacy.json](archive-privacy.json), [twins-tests.txt](twins-tests.txt) |
| S16 | Надёжность | PASS | 1 млн событий, 0 расхождений. Проверены перезапуск наблюдателя, отказы панели и ридера, откат, имитация заполнения диска и восстановление отчёта и очереди. Браузер 720 загрузок и ресурсный тест по 144 запроса на вариант в каждой зоне. [stress.json](stress.json), [browser-pair.json](browser-pair.json), [browser-loads.json](browser-loads.json), [http-primary.json](http-primary.json), [http-alternate.json](http-alternate.json), [twins-tests.txt](twins-tests.txt) |
| S17 | Сдача | PASS | Единая команда вывела фактические статусы S01–S17 и проверила комплект хешей. Постоянный тест подтверждает отказ при отсутствующем доказательстве. Полный прогон подключён к CI. [checks.json](checks.json), [summary.json](summary.json), [verification.txt](verification.txt), [SHA256SUMS](SHA256SUMS) |

## Повторение

[Инструкция повторения](../../../stage-04/RUNBOOK.md). Go 1.27.0, Node.js 24.14.0, Chrome 159.0.8154.59, локальный Nginx 1.28 в Docker. Основной прогон и отдельные пробы выполнялись в Windows, установка и гонки проверялись в Linux-контейнерах без сети. Время завершения указано в [протоколе команд](verification.txt).

```powershell
$env:HASHCRAB_CHROMIUM = (Get-Command chrome.exe -ErrorAction SilentlyContinue).Source
if (!$env:HASHCRAB_CHROMIUM) { $env:HASHCRAB_CHROMIUM = "C:/Program Files/Google/Chrome/Application/chrome.exe" }
$out = Join-Path ([IO.Path]::GetTempPath()) ('hashcrab-stage04-' + [guid]::NewGuid())
go run -mod=readonly ./cmd/stage04-check --config config/lab.twins.yaml --out $out
pwsh -NoProfile -File docs/reviews/stage-04/2026-12-17-dev-02/verify-evidence.ps1 -Root $out
```

Длительная проверка на целевом VPS, рабочие учётные данные Google, рабочий TLS, systemd в режиме `--enable` и отправка IndexNow на VPS остаются за шлюзом `VPS_PENDING`. Для источников Google использованы локальные имитаторы, для Bing AI — нормализованные локальные выгрузки. Документ фиксирует локальную проверку исполнителя и передаётся координатору для независимого повтора.

