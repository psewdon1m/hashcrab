# HashCrab · Сдача версии этапа 6.1

22 декабря 2026 года, Стамбул. Итог разработчика — **5 PASS по R01–R05**. Версия готова к независимой аттестации перед закрытой установкой.

## Опубликованная версия

`v0.0.7` указывает на `f05a1b04efb2ba959eeaae4dd6ad280d7f1f22a6`. Скачаны 11 публичных активов. Хеш манифеста совпал с кандидатом, прошедшим opening и upgrade. Чистый Ubuntu runner установил опубликованный комплект из GitHub Latest и при повторе вернул UNCHANGED.

[GitHub Latest](https://github.com/psewdon1m/hashcrab/releases/tag/v0.0.7) · [CI точного SHA](https://github.com/psewdon1m/hashcrab/actions/runs/51090857140) · [Релизный workflow](https://github.com/psewdon1m/hashcrab/actions/runs/51096720738) · [Установка после публикации](https://github.com/psewdon1m/hashcrab/actions/runs/51096720738/job/157784125928) · [Архивы GitHub](github-archives.json) · [Контрольная сумма вложений](release-assets.json)

| Роль | GHCR latest | Закреплённый образ |
| --- | --- | --- |
| App | `ghcr.io/psewdon1m/hashcrab:latest` | `ghcr.io/psewdon1m/hashcrab@sha256:a142012dfb6dee089d2eb756deeefd2a7aa3d31f7f74f9fab81aaac10c3c11df` |
| Reader | `ghcr.io/psewdon1m/hashcrab-reader:latest` | `ghcr.io/psewdon1m/hashcrab-reader@sha256:3f63d69287a4a90b0bfc4082531d9adc76dec0fefa13f98487816eba117d7b1b` |

Независимый Docker с пустым профилем скачал оба образа по latest, версии, SHA-тегу и digest. Проверены метки исходного SHA и версии, ОС и архитектура linux/amd64. [Проверка GHCR](anonymous-ghcr.json) · [Манифест](deployment.json).

## Результаты R01–R05

| ID | Область | Статус | Результат и доказательства |
| --- | --- | --- | --- |
| R01 | Воспроизводимая поставка | PASS | Проверены точный CI, обе установки кандидата, GitHub Latest, публичный published и восемь анонимных загрузок GHCR. [ci-jobs.json](ci-jobs.json) · [ci-summary.json](ci-summary.json) · [ci-verified-file-count.txt](ci-verified-file-count.txt) · [ci-stress.json](ci-stress.json) · [vm-resource-load.json](vm-resource-load.json) · [release-jobs.json](release-jobs.json) · [release-assets.json](release-assets.json) · [anonymous-ghcr.json](anonymous-ghcr.json) · [published-install.json](published-install.json) · [published-repeat.json](published-repeat.json) |
| R02 | Подготовка и безопасная репетиция IndexNow | PASS | На закрытой новой установке с предварительным будущим T0 один loopback POST содержал ровно 81 URL V1, повтор не создал запрос. Обход по TLS подтвердил, что файл доступен только на V1 в тестовом открытии. После перезапуска ключ и очередь сохранены. [published-indexnow-loopback.json](published-indexnow-loopback.json) · [published-indexnow-repeat.json](published-indexnow-repeat.json) · [published-indexnow-proof.json](published-indexnow-proof.json) · [published-indexnow-after-restart.json](published-indexnow-after-restart.json) |
| R03 | Контролируемая разовая отправка | PASS | Отсутствие подтверждения, неверный хеш и локальный допуск отклонены. Go-регрессия проверяет целостный live claim, изоляцию dry-run и отказ повтора при незавершённой попытке. Режим off закрыл файл и сохранил очередь. Уведомления во внешний IndexNow не отправлялись. [published-indexnow-proof.json](published-indexnow-proof.json) · [published-indexnow-status.json](published-indexnow-status.json) · [ci-jobs.json](ci-jobs.json) |
| R04 | Внешняя выдача под общим шлюзом | PASS | Отдельная сеть получила 404 → 200 → 404 для четырёх публичных сайтов и двух файлов на каждом из двух агентских имён. API и панель оставались закрыты. Частичная выдача закрыла шлюз и записала INVALID, V0 сохранил минимальный профиль. [published-gate-proof.json](published-gate-proof.json) · [published-gate-partial-result.json](published-gate-partial-result.json) · [published-indexnow-proof.json](published-indexnow-proof.json) |
| R05 | Перенос даты и эксплуатация | PASS | Рабочий T0 можно назначить до допуска. Новый снимок сохраняет план пар и исходные записи. Прежние отчёты и эксперимент остаются в БД, попытка использовать прежний допуск отклоняется. Проверены реестр, локальный импорт на D35, метрики, предупреждения и независимое восстановление. [published-reschedule.json](published-reschedule.json) · [published-reschedule-proof.json](published-reschedule-proof.json) · [published-final-offline.json](published-final-offline.json) · [published-final-window.json](published-final-window.json) · [published-installed-doctor.json](published-installed-doctor.json) · [upgrade-external-proof.json](upgrade-external-proof.json) · [published-restore-continuity.json](published-restore-continuity.json) · [published-monitor-proof.json](published-monitor-proof.json) |

## Совместимость с принятыми этапами

S01–S17 дали 17 PASS. Сверено 7742 контрольных сумм и прежний профиль. На 1000000 основных событиях 0 расхождений. [Сводка](ci-summary.json) · [Сверка](ci-stress.json) · [Опорный профиль](ci-baseline.json).

Штатные проверки поставки этапа 5 повторены в CI, в двух кандидатных установках и с публичным Latest. На ограниченной Ubuntu VM без swap проверено 4500 запросов за 900 секунд. Все ответы 200, принято 4050 из 4050 фактов, догон 1,34 с. Сохранение версии после перезапуска, восстановление SQLite и отрицательные проверки A/B подтверждены. [Нагрузка](vm-resource-load.json) · [Перезапуск](vm-after-reboot.json) · [Откат](vm-readiness-rollback.json).

Локальная отдельная матрица использовала скачанный установщик v0.0.6 и образы исходной ревизии, отражённые в loopback-реестре стенда. A → B → A → B сохранил окно и очередь. Нормализованный отчёт D35 остался доступен отдельно, повторный импорт вернул прежний хеш, поле хеша расчёта и SHA-256 замороженного JSON совпали со значениями до импорта. [Откат на v0.0.6](local-upgrade-rollback.json) · [Поздние данные](local-upgrade-external-proof.json).

Первые два прогона остановились на новых проверках. Сверка D35 сначала сравнивала хеш расчёта и SHA-256 всего сохранённого документа. Проверка после снятия имитированного 200 с неверным HTML использовала прежний маркер поколения Nginx. Сверка теперь проверяет оба идентификатора отдельно, а при восстановлении используется новый маркер. [Ранний прогон 71a96af](https://github.com/psewdon1m/hashcrab/actions/runs/51088703027) · [Ранний прогон 6bf974b](https://github.com/psewdon1m/hashcrab/actions/runs/51089770378).

## Передача на закрытую установку

Порядок скачивания закреплённых образов, проверки TLS, повторной установки, отката, резервной копии, переноса T0 и выключения IndexNow приведён в [инструкции оператора](../../../stage-05/RUNBOOK.md). Для повторения проверок на одноразовом стенде используйте `deploy/stage05/fixture.sh VERIFIED_KIT EVIDENCE_DIR [REFERENCE_KIT]`. Сверка доказательств выполняется командой `sha256sum --check SHA256SUMS` из папки отчёта.

Независимая приёмка версии и установка на рабочий VPS относятся к следующим шагам координатора и серверного исполнителя. Все публичные переходы в этой сдаче выполнялись в зарезервированной зоне одноразового стенда. Суточная нагрузка, рабочий допуск, DNS, настоящие уведомления IndexNow и приёмка VPS отложены до отдельных поручений.

[Машинная матрица](checks.json) · [Контрольные суммы](SHA256SUMS)
