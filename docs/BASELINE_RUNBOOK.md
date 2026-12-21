# Baseline runbook

## За 14–7 дней

1. Развернуть production-like staging.
2. Сопоставить вывод `hashcrab hosts --config /etc/hashcrab/lab.yaml` с [планом одной зоны](VPS_INFRASTRUCTURE.md). Подтвердить DNS и TLS семи поддоменов, соответствие каждой пары одному сайту и закрытый доступ к панели.
3. Установить и включить chrony; использовать UTC.
4. Подтвердить владение общим доменом и доступ к данным трёх публичных сайтов в Search Console и Bing. Карты сайтов отправить только в Day 0.
5. Сгенерировать полный corpus и assignment manifest.
6. Выполнить offline search preflight.
7. Запустить synthetic traffic, classification и aggregation.
8. Проверить alerts, retention и key epochs.
9. Выполнить million-event reconciliation test.
10. Создать backup и восстановить его на чистой копии.

Staging закрыт authentication/IP allowlist и не должен быть доступен crawler discovery.

## За 7–1 день

1. Выполнить 24-часовой soak.
2. Проверить storage projection на 90 дней.
3. Проверить ObserverDown/C4CDown/SQLiteLocked scenarios.
4. Проверить rename/create и copytruncate.
5. Зафиксировать:
   - experiment protocol version;
   - classifier/registry/aggregation versions;
   - edge and safety policies;
   - encryption/fingerprint key epochs;
   - assignment manifest hash.
6. Выполнить dry-run baseline report.
7. Закрыть каждый пункт acceptance checklist доказательством.

## Day 0 freeze

Перед открытием создаётся immutable snapshot:

```text
page_id
site_id
canonical_path
treatment_id
published_at
canonical_hash
artifact_hashes
content_snapshot_version
```

После freeze:

- deployment artifacts повторно хешируются на VPS;
- assignment становится immutable;
- создаётся observation window и denominator snapshot;
- staging restrictions снимаются атомарно для всего корпуса;
- sitemap отправляется в Search Console/Bing;
- публикация и отправка timestamps заносятся в audit log.

Если сайты невозможно открыть согласованно, baseline не начинается, а incident фиксируется до повторного Day 0.

## Ежедневные операции Days 0–27

Проверить:

- sites/agent hosts/TLS;
- clock synchronization;
- disk, raw logs, SQLite и WAL;
- ingestion lag и backlog;
- reconciliation по закрытым generations;
- dead letters и collisions;
- classification backlog;
- registry update status;
- unknown/spoof spikes;
- active safety intervals;
- backup status;
- treatment/page counts и content snapshot hash.

Запрещено:

- менять assignment;
- редактировать content artifacts;
- добавлять discovery factor;
- включать capability/mining/work requirements;
- исправлять историческое событие вручную.

Необходимое исправление оформляется incident + protocol deviation. Изменение контента создаёт новую snapshot version и может потребовать перезапуска эксперимента.

## Registry updates

Новая версия:

1. загружается и валидируется;
2. получает source-set hash;
3. сравнивается с предыдущей;
4. сохраняется как immutable registry version;
5. активируется отдельным audit event.

Существующая classification event не изменяется. Новая классификация создаётся новой записью.

## Safety incident

При disk/safety threshold:

1. сохранить safety action start;
2. ограничить необязательные probe/agent endpoints;
3. сохранить canonical HTML и verified search access;
4. устранить причину;
5. закрыть safety interval;
6. отметить период в baseline report.

## Day 28

1. Закрыть observation window.
2. Зафиксировать input watermark.
3. Выполнить финальный aggregation run.
4. Проверить data quality и reconciliation.
5. Создать immutable report snapshot.
6. Создать и проверить backup.
7. Сформировать human-readable report.
8. Установить статус `SUFFICIENT` или `INSUFFICIENT_DATA`.

Переход к capability phase выполняется отдельным решением и не изменяет baseline snapshot.

## Закрытие окна v2

1. Дождаться конца окна UTC и завершения загрузки журналов. Выполнить `ingest` и `classify` с версией реестра окна. Проверить сверку и задержку в панели.
2. Выполнить `hashcrab aggregate --config <file> --window <id>`. Проверить качество источников, пороги и интервалы protection.
3. Выполнить `hashcrab freeze --config <file> --window <id>`. Команда сравнивает актуальный идентификатор входа с последним завершённым расчётом этого окна. Если вход изменился, повторить агрегацию, затем freeze.
4. Выполнить `hashcrab report --config <file> --window <id> --persist`. Сохранённое время и хеш воспроизводятся повторным вызовом. В интерфейсе «Reports» выбрать нужный снимок. Для поздних событий сохранить первичный результат и завести отдельный анализ.
5. Для перехода к VPS повторить сценарии A/B/C на редакционном выпуске. Команда и оставшиеся инфраструктурные проверки описаны в [инструкции этапа 1](stage-01/README.md).

Подготавливайте выпуск через `prepare` или `import`. При попытке открыть с существующим ID окна другой выпуск исходный каталог и настройки окна сохраняются. Для другого снимка задайте отдельный ID. Если вы обновили схему наблюдения и окно открыто, пересчитайте его через `aggregate` перед `freeze`. Сверьте счётчики приёма, включая повторы с неизвестной областью в старых источниках.
