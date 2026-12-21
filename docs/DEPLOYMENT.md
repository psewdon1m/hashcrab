# Deployment

Target: отдельный Debian/Ubuntu VPS, минимум 1 vCPU, 2 GiB RAM, 20 GiB SSD.
Public content остаётся static-first и не зависит от SQLite/Go service.

Для отдельного профиля `seo-geo-twins.v1` действует [инструкция этапа 4](stage-04/RUNBOOK.md) с ролями 4+2+1, собственным выпуском и базой.

## До bootstrap

1. Скопировать `deploy/config/lab.production.yaml` в отдельный локальный файл на VPS,
   например `/root/hashcrab-lab.yaml`. Этот файл намеренно не изменяет immutable
   release ZIP.
2. Заменить все семь вхождений `hashcrab.example` одним зарегистрированным доменом без протокола и завершающей точки. Указать дату публикации, уникальную версию рабочего снимка и период действия ключей. Сохранить `baseline-protocol.v2`.
3. Создать [семь записей в одной DNS-зоне](VPS_INFRASTRUCTURE.md) с адресом VPS. Добавлять AAAA только при работающем IPv6. Проверить все имена через `hashcrab hosts --config /root/hashcrab-lab.yaml` в новой сборке. Использовать закрытый стенд до Day 0.
4. Подготовить immutable release ZIP и его SHA-256 из tag workflow.
5. Убедиться, что VPS выделен под эту платформу: bootstrap временно останавливает
   Nginx для ACME standalone challenge.

## Bootstrap

```bash
export HASHCRAB_RELEASE_URL='https://releases.example/hashcrab-v1.0.0-linux-amd64.zip'
export HASHCRAB_RELEASE_SHA256='<64 hex>'
export HASHCRAB_CONFIG_SOURCE='/root/hashcrab-lab.yaml'
export HASHCRAB_ACME_EMAIL='ops@example.org'
sudo -E bash deploy/bootstrap.sh
```

Установщик получает список семи поддоменов из проверенного YAML командой `hosts`. Ручной список имён в переменных среды больше не нужен. При расхождении с установленной конфигурацией процесс останавливается до запроса сертификата. Для перехода с прежнего стенда используйте отдельную чистую установку, сохранив прежние данные.

Bootstrap проверяет контрольную сумму выпуска, устанавливает Nginx, certbot и chrony, требует NTP и UTC, получает один сертификат на все семь имён и запускает установщик. Установщик выполняет следующие действия.

- создаёт непривилегированного `hashcrab`;
- генерирует secrets и показывает случайные пароли ровно один раз;
- компилирует hostnames в Nginx config;
- создаёт corpus и official registry snapshot;
- выполняет offline preflight до запуска сервисов;
- включает control service и ingestion/classification/aggregation/registry/safety/
  monitor/backup/retention timers; registry timer создаёт только immutable candidate
  и не меняет pinned baseline version автоматически;
- выполняет `nginx -t` и loopback health gate.

## Live preflight

```bash
sudo bash deploy/preflight.sh
```

Скрипт проверяет NTP/UTC, offline snapshot, live canonical/robots/sitemap/RSS,
agent mode `OFF`, control health, `traffic_origin=internal`, затем создаёт backup и
реально восстанавливает его в новый test path.

После этого вручную обязательны: ownership в Google Search Console/Bing Webmaster,
editorial review 216 pages, sitemap submission только на Day 0 и 24-hour soak.

## Restore drill

```bash
hashcrab verify-backup --path /var/lib/hashcrab/backups/<backup>.zip
hashcrab restore --path /var/lib/hashcrab/backups/<backup>.zip \
  --target /var/lib/hashcrab/restore-tests/hashcrab.db
sqlite3 /var/lib/hashcrab/restore-tests/hashcrab.db 'PRAGMA integrity_check;'
```

Restore никогда не перезаписывает существующую базу. Переключение production DB на
восстановленную копию — отдельное операторское действие после остановки writers.
