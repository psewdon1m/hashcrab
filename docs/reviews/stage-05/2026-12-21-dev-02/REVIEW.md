# Этап 5 · Повторная сдача разработчика

21–22 декабря 2026 года, Стамбул. Работа продолжена после оценки 14 PASS и 4 FAIL у v0.0.3. Исходная аттестация координатора хранится отдельно в `docs/reviews/stage-05/2026-12-21-coordinator-01/`. [Предыдущая сдача](../2026-12-21-dev-01/REVIEW.md) · [ТЗ](../../../STAGE_05_RELEASE_AND_DEPLOYMENT.md).

## Воспроизведение на предыдущем выпуске

На одноразовой Ubuntu скрипты `live-check.sh`, `gate-check.sh` и `readiness-check.sh` выполнены из скачанного v0.0.3. В корректно доступном тестовом каталоге после открытия имитации SQLite показала OBSERVING, внутри ответы 200 сохранились, извне все четыре запроса остались 404. Имитированный отказ V0 вернул 503 при V1=200, прежняя готовность сообщила успех. На закрытом профиле шесть фактов сохранились при повторе и восстановлении SQLite. [Сводка воспроизведения](local-v0.0.3-reproduction.json).

## Исправления

| Критерий | Изменение и локальная проверка |
| --- | --- |
| D07 | Допуск и подтверждение отделены от установки. Открытие четырёх сайтов использует один переключатель Nginx. В отдельном сетевом пространстве подтверждены 404 → 200 → 404, V1 MCP, запрет доступа к управлению, неверный допуск и INVALID с причиной asymmetric-opening при частичной выдаче. Auto-restore тестовой SQLite использовался только для независимого повторения положительной ветки. Свежие данные реестра закрепляются до допуска, исходное назначение при переходе с v0.0.3 остаётся в аудите. Go-тест с локальным HTTPS-источником проверяет блокировку устаревшего реестра. [Переход](local-opening-gate-proof.json) · [Инцидент](local-opening-gate-partial-result.json) · [Источник и хеш](local-opening-gate-success-registry.json) |
| D11 | Готовность привязана к поколению Nginx, доверенному TLS семи имён, HTTP, хешам страниц обеих сторон и границам V0/V1. Реальный отрицательный сценарий вернул A при 503 на V0. После имитации прерывания восстановились A, целостность SQLite и очередь. Повторный install отказал при неправильном HTML с кодом 200. [Откат](local-upgrade-readiness-rollback.json) |
| D03 | Секреты вынесены за пределы общего тома. Panel и ingest получили собственные файлы, monitor обходится без секретов. Reader получает единственный закреплённый план, проверяет инвентарь опубликованного снимка и лишён редакционного каталога, БД, сырых логов и сети. Проверены фактические тома и чтение от UID ролей с искусственным маркером. [Границы](local-opening-role-isolation.json) |
| D09 | Вернулись отдельный monitor, проверка TLS, лаг, таймеры, копии, подсчёт ресурсов и переключатели. Неверный HTML вызвал тревогу, восстановление сняло её. Монитор добавил 0 байт в журнал измерений. MCP выключен и восстановлен, IndexNow сохранил OFF. [Монитор](local-opening-monitor-proof.json) · [Выключатели](local-opening-delivery-switches.json) |

Оба локальных сценария завершились кодом 0. Использовались изолированные образы и реестр на loopback. OCI digest рабочего выпуска определяются отдельным релизным workflow. Подготовка, диагностика, закрытие, обновление с v0.0.3 и восстановление описаны в [инструкции оператора](../../../stage-05/RUNBOOK.md).

Отдельно проверено обновление с опубликованного v0.0.3 и закрытый откат на него. Новый снимок реестра закреплён на прежнем ID до допуска и записан в аудит вместе со старым хешем. SQLite осталась целой, обе климатические страницы вернули 200. [Совместимость с v0.0.3](local-v0.0.3-upgrade.json).

## Повторный CI и публикация

Кандидат v0.0.4 (`a40c09e16f684bb3cb31c18ad0f9d19e3aabe282`) прошёл полный CI и обе чистые проверки перед продвижением. Новый runner получил HTTP 403 во время чтения ресурсов GitHub в bootstrap. Штатное восстановление вернуло `v0.0.3` в Latest и прежние digest обоих образов. [CI v0.0.4](https://github.com/psewdon1m/hashcrab/actions/runs/50883270941) · [Релизный прогон v0.0.4](https://github.com/psewdon1m/hashcrab/actions/runs/50887458549) · [Восстановление](v0.0.4-recovery.json).

В `9e30f9989bfcbc96bdc5ce966eb65e202a21f799` добавлена ограниченная аутентификация метаданных через API репозитория. Вложения скачиваются по публичным HTTPS-ссылкам с прежней проверкой целостности, токен не передаётся по редиректам. [CI v0.0.5](https://github.com/psewdon1m/hashcrab/actions/runs/50888769876).

Кандидат v0.0.5 прошёл обе проверки установки до продвижения. Установка после продвижения выявила, что проверка формата отвергала штатный непрозрачный токен Actions. Восстановление повторно вернуло v0.0.3 и оба прежних digest. У v0.0.4 и v0.0.5 сохранены теги, черновики и все активы. Проверка принимает непрозрачное значение и отклоняет пробельные и управляющие символы. В основном CI проверяется авторизованное чтение актуального выпуска с идентичным окружением до создания нового тега. [Прогон v0.0.5](https://github.com/psewdon1m/hashcrab/actions/runs/50892779767) · [Восстановление](v0.0.5-recovery.json).

Точный CI v0.0.6 подтвердил 17 PASS по S01–S17 и 7 742 контрольные суммы. В сверке на миллионе основных событий расхождений нет. Хеш прежнего профиля остался `7705bda24f36b74d94e9a2ea0fb46501496a335d233dc815dd52882aaba7e277`. [Сверка](ci-stress.json) · [Матрица](ci-summary.json) · [Предыдущий профиль](ci-baseline.json).

## Выпуск и чистая установка

**v0.0.6 · 694ed61bf22afb1a5d5964aafe419d43b9578a9e**. Итог разработчика — **18 PASS**. [CI](https://github.com/psewdon1m/hashcrab/actions/runs/50893997538) · [Релизный workflow](https://github.com/psewdon1m/hashcrab/actions/runs/50897843545) · [GitHub Latest](https://github.com/psewdon1m/hashcrab/releases/tag/v0.0.6) · [Чистый Ubuntu runner](https://github.com/psewdon1m/hashcrab/actions/runs/50897843545/job/157113439663) · [Хеши вложений](release-assets.json).

| Роль | Последний тег | Проверенная ссылка установки |
| --- | --- | --- |
| App | `ghcr.io/psewdon1m/hashcrab:latest` | `ghcr.io/psewdon1m/hashcrab@sha256:55377cde240ef3eb4ab0ff1504d23dbad49d1cf060c313d2a78849e8966dc8cf` |
| Reader | `ghcr.io/psewdon1m/hashcrab-reader:latest` | `ghcr.io/psewdon1m/hashcrab-reader@sha256:317a622634eded17633ef1b54d2928fc36db3295385b4cbc0c69d5e839ded83f` |

Оба пакета скачиваются анонимно. Сверены `latest`, `v0.0.6`, `sha-694ed61bf22afb1a5d5964aafe419d43b9578a9e` и закреплённые ссылки. [Проверка GHCR](anonymous-ghcr.json) · [Проверка получателя](published-registry-access.json) · [Манифест](deployment.json).

## D01–D18

| ID | Область | Статус | Проверяемый итог |
| --- | --- | --- | --- |
| D01 | CI точного SHA | PASS | Основной GitHub CI, сборка app и reader под linux/amd64, Go race, ShellCheck и проверки поставки прошли. [ci-jobs.json](ci-jobs.json) · [ci-app-image.json](ci-app-image.json) · [ci-reader-image.json](ci-reader-image.json) |
| D02 | S01–S17 | PASS | Пройдены все 17 критериев этапа 4. Сверены контрольные суммы и сохранён прежний baseline. [ci-summary.json](ci-summary.json) · [ci-baseline.json](ci-baseline.json) · [ci-manifest-verification.json](ci-manifest-verification.json) |
| D03 | Изоляция | PASS | Синтетические проверки томов и UID подтвердили разделение panel, observer, monitor и reader. OCI-образы прошли инвентаризацию. [published-role-isolation.json](published-role-isolation.json) · [published-reader-isolation.json](published-reader-isolation.json) · [ci-app-files.txt](ci-app-files.txt) · [ci-reader-files.txt](ci-reader-files.txt) |
| D04 | Чистая установка | PASS | Опубликованный архив поставлен на новом Ubuntu runner без checkout. Повтор установки дал UNCHANGED. [published-install.json](published-install.json) · [published-repeat.json](published-repeat.json) · [published-fixture.json](published-fixture.json) |
| D05 | Конфигурация | PASS | Подтверждены root-only env, две учётные записи, сохранение секретов при повторе и отказ при конфликте портов. [published-port-conflicts.json](published-port-conflicts.json) · [published-fixture.json](published-fixture.json) · [vm-port-conflicts.json](vm-port-conflicts.json) |
| D06 | TLS | PASS | Все семь имён подтвердили доверенную HTTPS-выдачу. Валидная ротация изменила один отпечаток, ошибочное продление сохранило прежние ответы. [published-tls-before.txt](published-tls-before.txt) · [published-tls-after.txt](published-tls-after.txt) · [published-fixture.json](published-fixture.json) |
| D07 | Допуск выдачи | PASS | Четыре сайта прошли 404 → 200 → 404 с отдельного сетевого клиента. Неверный допуск отклонён, частичное открытие закрыто, устаревший реестр отклонён в Go-регрессии. Привязка свежего источника закреплена и отражена в аудите. [published-gate-proof.json](published-gate-proof.json) · [published-gate-partial-result.json](published-gate-partial-result.json) · [published-gate-success-registry.json](published-gate-success-registry.json) · [published-gate-closed.json](published-gate-closed.json) · [local-v0.0.3-upgrade.json](local-v0.0.3-upgrade.json) · [published-gate-open.json](published-gate-open.json) |
| D08 | Приём и сверка | PASS | Запросы хоста и клиента из отдельной сети различались по фактическому адресу. Опрос monitor не изменил сырой журнал. На нагрузке получено 4 050 из 4 050 фактов. [published-monitor-proof.json](published-monitor-proof.json) · [vm-resource-load.json](vm-resource-load.json) · [ci-stress.json](ci-stress.json) |
| D09 | Диагностика и мониторинг | PASS | После перезапуска активна одна группа таймеров из трёх заданий. Подтверждены обнаружение и снятие тревоги, TLS, ресурсы, проверенная копия и независимые выключатели. [published-monitor-proof.json](published-monitor-proof.json) · [published-delivery-switches.json](published-delivery-switches.json) · [published-status.json](published-status.json) · [published-doctor.json](published-doctor.json) · [vm-after-reboot.json](vm-after-reboot.json) |
| D10 | Смена версий | PASS | Прогон A → B → A → B сохранил хеш закрытого отчёта. В OBSERVING смена выпуска блокировалась. [upgrade-window.json](upgrade-window.json) · [upgrade-rollback.json](upgrade-rollback.json) · [vm-window.json](vm-window.json) |
| D11 | Отказ и возврат A | PASS | Реальный 503 на V0 привёл к откату. После прерванного переключения вернулся A, повторная установка отклонила неверное тело при статусе 200. Подтверждён отказ при нехватке диска. [upgrade-readiness-rollback.json](upgrade-readiness-rollback.json) · [vm-readiness-rollback.json](vm-readiness-rollback.json) · [vm-low-disk.json](vm-low-disk.json) · [published-gate-partial-result.json](published-gate-partial-result.json) |
| D12 | Восстановление | PASS | SQLite прошла integrity_check. Восстановленная панель работала, принят один новый факт, при повторе новых фактов нет. Повреждённая копия отклонена. [published-restore-continuity.json](published-restore-continuity.json) · [vm-restore-continuity.json](vm-restore-continuity.json) |
| D13 | Бюджет VM | PASS | Выполнены 900 секунд профиля §5.6 на отдельной Ubuntu. Все 4 500 ответов 200, очередь обработана, предыдущая версия сохранена. [vm-resource-load.json](vm-resource-load.json) · [vm-after-reboot.json](vm-after-reboot.json) |
| D14 | Контракты доставки | PASS | Гейт использовал прошедший точный CI. Сохранены SBOM и provenance обоих образов. Негативные контрактные проверки и контроль целостности поставки прошли. [release-jobs.json](release-jobs.json) · [release-assets.json](release-assets.json) · [app-sbom.json](app-sbom.json) · [reader-sbom.json](reader-sbom.json) · [app-provenance.json](app-provenance.json) · [reader-provenance.json](reader-provenance.json) · [v0.0.4-recovery.json](v0.0.4-recovery.json) · [v0.0.5-recovery.json](v0.0.5-recovery.json) |
| D15 | GitHub Latest | PASS | Стабильный выпуск доступен как Latest. Скачаны и сверены все активы, исходный SHA и реестр образов. v0.0.3 остался отдельным выпуском. [release-jobs.json](release-jobs.json) · [release-assets.json](release-assets.json) · [deployment.json](deployment.json) · [previous-stable.json](previous-stable.json) · [release-manifest-comparison.json](release-manifest-comparison.json) · [release-SHA256SUMS.txt](release-SHA256SUMS.txt) |
| D16 | GHCR | PASS | Для каждого образа опубликованы и анонимно скачаны latest, версия, SHA-тег и digest. Все указатели совпали с закреплённым OCI-индексом. [anonymous-ghcr.json](anonymous-ghcr.json) · [published-registry-access.json](published-registry-access.json) · [deployment.json](deployment.json) |
| D17 | Опубликованная чистая установка | PASS | Свежий Ubuntu runner скачал GitHub Latest, проверил и установил комплект. Пройдены TLS, роли, допуск, MCP, приём событий, восстановление и перезапуск. [published-fixture.json](published-fixture.json) · [published-gate-proof.json](published-gate-proof.json) · [published-install.json](published-install.json) · [published-restore-continuity.json](published-restore-continuity.json) · [published-gate-closed.json](published-gate-closed.json) · [published-role-isolation.json](published-role-isolation.json) |
| D18 | Комплект для приёмки | PASS | Инструкция обновлена, результаты и архивы привязаны к выпуску. Проверены локальные ссылки и контрольные суммы отчёта. [REVIEW.md](REVIEW.md) · [github-archives.json](github-archives.json) |

## Профиль Ubuntu VM

4 500 HTTPS-запросов за 900 секунд, 4 050 из 4 050 публичных фактов. Догон 2,29 с. Пик занятой памяти ОС 516 668 КиБ, CPU 1,31%, swap ноль. После ротации, копии и сохранения предыдущей версии свободно 17 098 375 168 байт из 19 682 557 952 (86,87%). [Исходные измерения](vm-resource-load.json).

| Запросы | Количество | p50, мс | p95, мс | p99, мс |
| --- | ---: | ---: | ---: | ---: |
| control | 450 | 5,15 | 16,75 | 20,07 |
| mcp | 450 | 5,32 | 16,97 | 19,66 |
| v0 | 1 800 | 4,41 | 15,56 | 19,77 |
| v1 | 1 800 | 4,94 | 15,93 | 19,26 |

Прирост SQLite 6 062 080 байт, WAL 4 214 792 байт, прирост сырых журналов 2 855 196 байт. Суммарный размер копий 4 335 017 байт. При круглосуточном удержании 5 запросов/с линейная модель без ротации даёт 23,97 ГБ за 28 суток и 77,05 ГБ за 90 суток. При таком же темпе семь суток сырого журнала занимают около 1,92 ГБ. SQLite, WAL, копии и предыдущий выпуск учитываются отдельно. Порог предупреждения в `status` поступает при свободном месте менее 20% или 4 ГиБ. Суточный прогон на целевом бюджете и допуск рабочего окна остаются отдельными.

Повторение опубликованной сверки — `python3 deploy/stage05/verify-published.py --version latest --out ./verified-latest`. Контроль приложенных доказательств — `python3 docs/reviews/stage-05/2026-12-21-dev-01/verify-submission.py docs/reviews/stage-05/2026-12-21-dev-02`. [Машинная сводка](checks.json) · [Инвентарь SHA-256](SHA256SUMS).
