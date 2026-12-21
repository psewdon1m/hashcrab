# Архитектура baseline MVP

## Стиль

[Схема DNS](adr/0006-single-domain.md) использует один домен. Три пары публичных и машинных хостов обслуживают три сайта. Закрытая панель и API используют седьмой поддомен `api`. Для каждого сайта действуют собственные canonical, robots, sitemap и RSS.

Платформа реализуется как static-first data plane и модульный монолит observation/control plane.

- Nginx обслуживает public HTML, assets и статические machine representations.
- Один Go-кодовый репозиторий собирает бинарник `hashcrab` с командами prepare/generate/preflight, registry-update, ingest/classify/aggregate, monitor/safety/retention, serve, report, backup/restore и stress.
- Команды могут работать как отдельные systemd units, но используют общие контракты и SQLite.
- Dashboard работает только через Control API.
- SQLite используется в WAL-режиме; запись координируется короткими транзакциями.

## Схема

```text
Internet
   |
   v
Nginx edge ----------------------> static sites remain available
   |
   +--> protected raw JSONL
             |
             v
       ingestion tailer
             |
             +--> request_facts
             +--> request_private (encrypted IP)
             +--> exposure events
             +--> ingestion checkpoints/dead letters
                         |
                         v
                classifier/verifier
                         |
                         v
                classification_events
                         |
                         v
                versioned aggregator
                         |
                         v
             summaries + provider_page_observations
                         |
                         v
                   Control API
                         |
                         v
                 read-only dashboard
```

Versioned configuration компилируется в статические artifacts и Nginx maps. Edge использует последнюю успешно проверенную конфигурацию и не обращается к Control API на каждый запрос.

## Компоненты

### Corpus compiler

Вход:

- sites и hubs;
- stable page IDs;
- pre-treatment complexity;
- experiment seed;
- templates и content records.

Выход:

- static site trees;
- treatment assignment manifest;
- content snapshot с SHA-256;
- sitemap, feeds и robots;
- Nginx maps route/page/treatment/representation;
- manifest для импорта в SQLite.

Compiler детерминирован: одинаковые входы и версия генератора дают одинаковый manifest и hashes.

### Edge

Edge отвечает только за HTTP truth:

- request ID;
- edge timestamp;
- host, method, URI и protocol;
- route class и representation из скомпилированных maps;
- response status, bytes и latency;
- User-Agent;
- edge-derived traffic origin;
- source IP в защищённом физическом raw log;
- policy/config versions.

Edge не выполняет DNS verification, CIDR classification, SQL lookup, mining или внешние API calls.

### Ingestion

Tailer читает только полные JSONL-строки. Cursor продвигается после commit успешного insert, duplicate acknowledgement либо durable dead-letter write.

Порядок одной строки:

1. чтение полной строки и ending byte offset;
2. schema validation и payload hash;
3. начало SQLite transaction;
4. insert normalized request fact;
5. encryption exact source IP;
6. insert private row и edge-derived exposure;
7. update checkpoint/counters;
8. commit;
9. переход к следующей строке.

### Classifier

Classifier работает асинхронно и создаёт append-only решение для пары:

```text
(request_id, classifier_version, registry_version)
```

Решение может быть перестроено, пока доступен необходимый private material. Старое решение не редактируется.

### Aggregator

Aggregator получает явные:

- observation window;
- classifier version;
- registry version;
- aggregation algorithm version;
- input watermark.

Результат публикуется атомарно. Повторный запуск с теми же входами идемпотентен.

### Control API и dashboard

Baseline API является read-only:

- `/api/control/v1/overview`;
- `/sites`;
- `/providers`;
- `/experiments`;
- `/ingestion`;
- `/safety`;
- `/system`;
- `/audit`;
- `/audit/events`;
- `/audit/export` (только Owner, bounded ZIP);
- `/reports/baseline`.

Production configuration меняется через versioned repository и deployment pipeline, а не через dashboard.

## Отказоустойчивость

| Сбой | Требуемое поведение |
|---|---|
| Observer остановлен | Nginx продолжает отдавать сайты и писать bounded rotated logs |
| SQLite BUSY/LOCKED | Cursor не двигается, применяется bounded retry |
| Dashboard/API недоступен | Data plane не затрагивается |
| Classifier недоступен | Request facts продолжают накапливаться |
| Aggregator упал | Последняя законченная версия read model остаётся доступна |
| Log rotation | Старый descriptor дочитывается, новый file identity получает generation |
| Disk pressure | Необязательные endpoints ограничиваются; canonical content сохраняется |
| Невалидная строка | Durable dead letter, затем cursor может продолжить |

## Production layout

```text
/opt/hashcrab/bin/hashcrab
/etc/hashcrab/lab.yaml
/etc/hashcrab/secrets.env
/var/lib/hashcrab/hashcrab.db
/var/lib/hashcrab/backups/
/var/log/nginx/hashcrab-edge-*.jsonl
/srv/hashcrab/sites/
/run/hashcrab/
```

Secrets никогда не входят в repository, static artifacts, dashboard или report snapshots.
