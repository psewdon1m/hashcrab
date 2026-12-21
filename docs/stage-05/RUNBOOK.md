# Выпуск и установка HashCrab

Выделите Ubuntu Server 24.04 amd64 с systemd, Python 3.12, nginx, curl, OpenSSL, jq, iproute2, Docker Engine 28+ и Compose v2. Используйте доверенный пакетный источник Docker. На только что подготовленной машине проверьте следующие команды.

```bash
cat /etc/os-release
uname -m
docker version
docker compose version
nginx -v
openssl version
df -h /
free -h
```

Рабочие параметры передаются при подготовке на хосте. Для каждого из web, models, climate-a, climate-b, agent-web, agent-models и api установщик проверяет существующий fullchain.pem и privkey.pem по схеме live/archive. Установка сохраняет чужие слушатели и файлы Nginx. Перечень имён и занятость порта проверяются до активации.

Хостовый Nginx пишет временную отметку со смещением в `edge_raw_event.twins.v2`. Приёмник приводит её к UTC и сохраняет хеш исходной строки для сверки. Профиль `edge_raw_event.v1` по-прежнему требует UTC на входе.

## Получение комплекта

Выберите стабильную версию на GitHub. Сверьте git-тег и SHA в CI и release. Возьмите скачиваемый bootstrap.sh из этого выпуска. До исполнения сверьте SHA-256 bootstrap с полем digest в ответе GitHub Releases API.

```bash
repo=psewdon1m/hashcrab
version=v0.0.3
api="https://api.github.com/repos/$repo/releases/tags/$version"
release_info=$(mktemp)
curl -fsS --proto '=https' "$api" -o "$release_info"
url=$(jq -er '.assets[] | select(.name=="bootstrap.sh") | .browser_download_url' "$release_info")
sha=$(jq -er '.assets[] | select(.name=="bootstrap.sh") | .digest | split(":")[1]' "$release_info")
test "$url" = "https://github.com/$repo/releases/download/$version/bootstrap.sh"
curl -fsSL --proto '=https' --proto-redir '=https' --max-redirs 4 --max-time 45 "$url" -o bootstrap.sh
printf '%s  bootstrap.sh\n' "$sha" | sha256sum --check
python3 bootstrap.sh --version "$version" --out ./hashcrab-kit
```

Для выбора текущей стабильной версии передайте latest. Bootstrap один раз запрашивает стабильный GitHub Release, сверяет идентификатор тега, размеры и хеши метаданных, распаковывает только обычные файлы по безопасным путям и сохраняет согласованный deployment.json. Доверие опирается на HTTPS к заданному проекту GitHub и данные его Releases API. SHA-256 рядом с файлом сам по себе издателя не подтверждает.

Публичный сценарий использует Docker без входа в GHCR. Если права получателя ограничены, потребуются уже выданные права чтения обоих пакетов. Передайте токен через Docker login с --password-stdin, используя защищённый источник. Установка тянет только два адреса с digest из deployment.json.

## Установка и операции

```bash
sudo ./hashcrab-kit/deploy.sh prepare --zone example.org --published 2027-02-01T00:00:00Z --snapshot approved-edition
sudo ./hashcrab-kit/deploy.sh doctor
sudo ./hashcrab-kit/deploy.sh install
sudo /srv/hashcrab-stage05/deploy.sh status
```

Prepare запрашивает два пароля без эха, пишет только bcrypt и создаёт ключи. Файл .env находится в корне установки под root с режимом 0600. Значения dotenv разбираются как данные. Смена настроек и даты требует проверки оператора. Закрытая установка обслуживает тестовые обращения через loopback. Разрешение внешнего чтения, рабочее окно и IndexNow относятся к отдельному допуску.

| Действие | Проверяемый результат |
| --- | --- |
| doctor | Корректная платформа, семь сертификатов, свободный локальный порт, доступные digest и запас диска. |
| status, logs | Активная версия и SHA, состояние операции, сводка окна и очереди. Журнал ограничен служебными полями. |
| update --check --version latest | Только проверить согласованный манифест и доступный пакет. |
| update --version vX.Y.Z | Загрузить проверенный комплект, сделать резервную копию и переключить после readiness. |
| rollback | Вернуть совместимую версию из локального комплекта. При OBSERVING операция блокируется. |
| backup | Записать и проверить новый конфиденциальный ZIP. |
| restore --archive FILE.zip --name clean | Восстановить в отдельную БД и проверить её. Рабочая копия сохраняется. |
| tls-reload | Проверить параметры всех семи сертификатов и перечитать Nginx при успехе. |

Ненулевой код требует изучить status и operation.json. ROLLED_BACK означает, что кандидат не принят и восстановлена прежняя версия. ROLLBACK_FAILED требует локальной проверки активной ссылки, включённого фрагмента Nginx и контейнеров. Сохраните текущий журнал, WAL и БД. Резервные архивы храните с доступом оператора, шифруйте отдельную внешнюю копию и храните ключи вне архива. Автоматическая подмена живой SQLite старой копией запрещена.

Для Certbot после отдельного подтверждения оператора вызовите /srv/hashcrab-stage05/deploy.sh tls-reload из deploy-hook обслуживающего экземпляра. Скрипт не выпускает сертификаты и не перераспределяет порт 80. Сверьте выбранный challenge с фактическим слушателем. Существует одна группа таймеров HashCrab для обработки журнала и обслуживающих задач.

## Проверка выпуска

```bash
bash deploy/stage05/check-local.sh
python3 deploy/stage05/verify-published.py --version latest --out ./verified-latest
```

Первый сценарий проверяет локальные контракты и состав образов. Для полного прогона этапа 4 используйте `stage04-check`. Проверка опубликованного выпуска скачивает вложения и проверяет анонимный pull всех указателей. Для ограниченного пакета работа с выданными отдельно правами чтения описана выше. Release workflow отдельно проверяет кандидат и опубликованный комплект.

[ТЗ и критерии](../STAGE_05_RELEASE_AND_DEPLOYMENT.md), [отчёт](ACCEPTANCE.md), [матрица](APPLICABILITY.md). На чистой машине fixture.sh принимает распакованный проверенный комплект и каталог доказательств. Сценарий предназначен для одноразового Ubuntu. Тест создаёт тестовые сертификаты и службы.
