# Безопасность и приватность

## Модель угроз

MVP предполагает:

- spoofed crawler User-Agent;
- log flooding и disk exhaustion;
- malformed JSON/log injection;
- replay и duplicate delivery;
- попытку объявить внешний запрос internal;
- компрометацию dashboard credentials;
- утечку exact IP или ключей;
- повреждение SQLite/backup;
- ошибочную конфигурацию, меняющую эксперимент.

## Exact IP

Nginx raw log с source IP:

- владелец root, группа ingester;
- directory mode 0750, files 0640 или строже;
- не обслуживается HTTP-сервером;
- не включается в обычный application backup;
- ротируется rename/create;
- удаляется после confirmed ingestion и не позднее семи дней.

Ingestion шифрует IP AES-256-GCM. Ключ задаётся через environment/secret file вне repository. В БД сохраняется key epoch, nonce и authenticated ciphertext.

Exact IP автоматически удаляется через 30 дней. После удаления full IP-based reclassification невозможна.

## Endpoint fingerprint

Fingerprint вычисляется HMAC-SHA-256 отдельным ключом. Encryption и fingerprint keys различны.

При rotation допускается dual-epoch bridge. Предыдущий HMAC key уничтожается после overlap. Long-term identity опирается на verified provider-agent, а не endpoint.

## Internal traffic

Признак internal/synthetic назначает edge:

- отдельный localhost/VPN source range;
- либо проверенный секретный monitor token;
- либо mTLS identity.

Nginx удаляет входные `X-Hashcrab-Traffic-Origin` и аналогичные headers до обработки. Неподтверждённый запрос всегда external.

Internal traffic остаётся в request facts и виден в operational views, но исключён из crawler and experiment metrics через обязательный SQL predicate.

## Dashboard

- только HTTPS;
- предпочтительно VPN или identity-aware proxy;
- session cookie: Secure, HttpOnly, SameSite=Strict;
- ограниченный session TTL;
- password hashes только bcrypt/Argon2;
- login rate limiting;
- CSRF token на state-changing requests;
- Owner и ReadOnly roles;
- все login/logout/failed-login события аудируются;
- private rows и raw payload не имеют HTTP endpoints.

Baseline API не предоставляет production mutation endpoints.

## Input safety

Edge ограничивает:

- request line;
- headers и User-Agent;
- body size;
- connection/read timeouts;
- source connection count;
- probe/agent rates;
- global emergency rate.

Ingestion ограничивает максимальную JSONL line и длины строковых полей. Ошибки в dashboard показываются только в sanitized form.

## Clock

Production VPS использует chrony или эквивалент. Сервисы работают в UTC.

Preflight проверяет:

- NTP synchronization active;
- timezone не влияет на serialization;
- offset находится в согласованном допуске;
- timestamp parser отклоняет события без timezone.

## Secrets

Secrets находятся в `/etc/hashcrab/secrets.env` с mode 0600. В логи запрещено писать:

- encryption/HMAC/session keys;
- internal monitor token;
- password hashes;
- decrypted source IP;
- raw Authorization/Cookie headers.

## Backup

Создание ZIP ограничено `limits.max_backup_bytes` (по умолчанию 1 GiB) до
атомарной публикации файла. Restore дополнительно проверяет число members,
размеры после распаковки, compression ratio, allowlist путей и SHA-256 каждого
member.

Backup шифруется вне приложения либо хранится в защищённом off-host location. Каждая копия проходит:

- SQLite integrity check;
- manifest/hash validation;
- периодическое восстановление на чистом пути;
- audit record.

Restore никогда не перезаписывает production database без отдельной ручной процедуры.
