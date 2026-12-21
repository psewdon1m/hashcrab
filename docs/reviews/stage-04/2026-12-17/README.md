# Доказательства этапа 4 · 17 декабря 2026

Локальный прогон исполнителя. [Отчёт S01–S17](../../../stage-04/ACCEPTANCE.md) фиксирует общий результат и ограничения. [Инструкция](../../../stage-04/RUNBOOK.md) содержит команды повтора.

| Проверка | Доказательства |
| --- | --- |
| Совместимость | [Baseline](baseline.json), [M12 на его снимке](m12-editorial.json), [нагрузка этапа 1](stage01-load.json), [этап 3](stage03-regression.json) |
| Снимок и пакет | [Сверка](manifest-verification.json), [две сборки](determinism.json), [Linux-архив](linux-archive.json), [переключение и откат](activation.txt), [различия пар](pair-differences.json) |
| HTTPS | [Первая зона](http-primary.json), [вторая зона](http-alternate.json) |
| Машинные данные | [MCP через Nginx и извлечение](mcp.json), [лимиты, ошибки и снятые объекты](mcp-boundaries.json) |
| Chromium | [Сводка 720 загрузок](browser-pair.json), [сырые лабораторные замеры](browser-loads.json), [V0](pair-v0.png), [V1](pair-v1.png), [панель](panel.json), [390 px](panel-390.png), [1440 px](panel-1440.png) |
| Интеграционные тесты | [SQL и импорт](twins-tests.txt), [14 случаев CLI, CSV, API и HTML](metric-parity.txt), [миллион входных событий](stress.json), [вывод дополнительных проверок](verification.txt) |
| Протокол команды | [Итог с дополнительными проверками](final-status.json), [сводка автоматического прогона](summary.json), [разбивка](checks.json), [контрольные суммы](SHA256SUMS) |

Архив и базы временных проверок воспроизводятся командами из инструкции. В каталоге сохранены сводки, результаты расчёта и скриншоты. Содержимое этого каталога относится к локальной проверке разработчиком.

