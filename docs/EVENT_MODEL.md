# Модель событий baseline MVP

## Общие правила

- JSON field names используют camelCase.
- Время — RFC 3339 с UTC suffix `Z` и максимально доступной точностью.
- `requestId` генерируется edge и уникален в рамках всей лаборатории.
- Каждая схема имеет immutable имя версии.
- Неизвестное поле разрешается; отсутствие обязательного поля является schema error.
- Raw payload hash вычисляется по точным байтам JSONL-строки без завершающего newline.

## Физический edge log

Принято одно защищённое raw-событие `edge_raw_event.v1`. Оно содержит source IP, доступно только root и группе ingester, ротируется через rename/create и удаляется не позднее семи дней после подтверждённого ingestion.

```json
{
  "schema": "edge_raw_event.v1",
  "requestId": "req-...",
  "timestamp": "2026-08-19T12:00:00.123Z",
  "siteId": "site-a",
  "hostname": "web.hashcrab.example",
  "method": "GET",
  "httpVersion": "HTTP/2.0",
  "path": "/articles/site-a-hub-1-low-01/",
  "routeClass": "content_html",
  "representation": "html",
  "status": 200,
  "responseBytes": 41822,
  "latencyMs": 31,
  "userAgent": "...",
  "sourceIp": "192.0.2.10",
  "trafficOrigin": "external",
  "originReason": "public-edge",
  "originPolicyVersion": "origin.v1",
  "pageId": "site-a-h1-low-01",
  "experimentId": "machine-packages-v1",
  "treatmentId": "machine",
  "edgePolicyVersion": "edge.v1",
  "contentSnapshotVersion": "baseline-content.v1"
}
```

Nginx-native transport may emit `requestTimeSeconds` instead of `latencyMs`, because
`$request_time` is measured in fractional seconds. Ingestion converts it to the
normalized integer `latency_ms` value. Exactly one latency representation is required.
The raw timestamp may use either `Z` or the equivalent `+00:00`; normalized storage
always uses `Z`.

Raw log является чувствительным транспортным форматом, но не analytical source of truth.

## Логическое edge-событие

После ingestion создаётся нормализованное `edge_request_event.v1` без exact IP. Оно сохраняет payload hash, source file identity и byte offset для аудита.

Classifier fields в нём запрещены.

## Private sidecar

`request_private` содержит:

- request ID;
- AES-256-GCM encrypted exact IP;
- encryption key epoch;
- expiry;
- current HMAC fingerprint;
- optional previous-epoch bridge fingerprint.

Nonce генерируется криптографически для каждой записи. Authentication data связывает ciphertext с request ID и key epoch.

## Traffic origin

Допустимые значения:

- `external` — обычный публичный запрос;
- `internal` — аутентифицированный monitor, CI или оператор;
- `synthetic` — контролируемый test/reference client;

`internal` и `synthetic` не входят в crawler metrics. Они не удаляются и используются для QA.

Origin назначается Nginx по доверенной конфигурации. Входной пользовательский заголовок сам по себе не является доказательством.

## Classification event

```json
{
  "schema": "classification_event.v1",
  "requestId": "req-...",
  "classifierVersion": "classifier.v1",
  "registryVersion": "registry.v1",
  "claimedAgent": "ExampleBot",
  "providerId": "example",
  "agentId": "example:searchbot",
  "automationClass": "verified_search_bot",
  "verificationMethod": "official_cidr",
  "identityConfidence": "VERIFIED_CIDR",
  "endpointFingerprint": "hmac:...",
  "fingerprintVersion": "endpoint-fp.v1",
  "keyEpoch": "2026-08",
  "classifiedAt": "2026-08-19T12:00:03Z"
}
```

Confidence:

- `CRYPTOGRAPHIC`;
- `VERIFIED_CIDR`;
- `VERIFIED_DNS`;
- `CLAIMED_ONLY`;
- `BEHAVIORAL`;
- `UNKNOWN`;
- `INTERNAL`.

## Exposure event

Edge не знает verified provider identity. Поэтому первоначальное событие содержит request ID, page, treatment и exposure kind, но provider/agent остаются null. Они присоединяются при aggregation по выбранному classification snapshot.

```json
{
  "schema": "experiment_exposure_event.v1",
  "requestId": "req-...",
  "experimentId": "machine-packages-v1",
  "pageId": "site-a-h1-low-01",
  "treatmentId": "machine",
  "exposureKind": "content_response",
  "exposedAt": "2026-08-19T12:00:00.123Z"
}
```

Idempotency key:

```text
request_id + experiment_id + exposure_kind
```

## Safety event

Каждое защитное вмешательство образует интервал:

```json
{
  "schema": "safety_action_event.v1",
  "actionId": "safety-...",
  "action": "unknown_automation_rate_limit",
  "startedAt": "...",
  "endedAt": null,
  "reason": "disk_usage_86_percent",
  "policyVersion": "safety.v1",
  "affectedRoutes": ["probe", "c4c_manifest"]
}
```

## Duplicate и collision

При существующем request ID:

- одинаковый payload hash — duplicate delivery, insert не повторяется;
- другой payload hash — `REQUEST_ID_COLLISION`, строка записывается в dead-letter и создаётся critical alert.

## Clock contract

- Edge timestamp является временем HTTP observation.
- `ingestedAt` фиксирует время durable ingestion.
- `classifiedAt` и `aggregatedAt` являются process timestamps.
- Sessionization и observation windows используют edge timestamp.
- Baseline preflight требует подтверждённой синхронизации системных часов.
- Clock correction никогда не переписывает исходный edge timestamp.

## Выдача статьи в методике v2

`edge_raw_event.v1` сохраняет исходную форму. Для HTTP-статистики используется один принятый `requestId` на завершённый запрос. Счётчики дублей, коллизий и брака относятся к приёму файла. Подтверждённая выдача для аналитики — GET со статусом 200 и положительным числом байтов на допустимом маршруте закреплённой статьи. Для Base учитывается HTML. Для Machine и Gateway также учитываются Markdown, JSON и Evidence.

`content_response` остаётся событием прежнего контракта. Новое `machine_rep_link` фиксирует предложение машинных представлений при успешной HTML-выдаче Machine или Gateway. Самостоятельная успешная выдача машинного представления учитывается и при первом обращении напрямую к его URL.

`/.well-known/c4c.json` и `/capabilities.json` считаются отдельно на agent-host соответствующего сайта. Для них сохраняются попытки и успешные выдачи. Эти события могут иметь пустые `pageId` и `treatmentId`. Время окна проверяется по моменту HTTP-события, включая доли секунды.

Проверка выдачи сопоставляет `routeClass` и `representation`: HTML соответствует `html`, Markdown — `markdown`, JSON, Evidence и оба пути Gateway — `json`. Несогласованная строка остаётся принятым HTTP-фактом и увеличивает число противоречий. Она не подтверждает выдачу статьи, формата или ответа Gateway.
