# Тестовая платформа наблюдения за краулерами и подготовки Compute-for-Content

## Экспериментальная архитектура, сбор событий, идентификация автоматического трафика и подготовка C4C Gateway

**Версия:** 0.2
**Дата:** 19 августа 2026 года
**Статус:** исходная концепция MVP. С 16 декабря 2026 года для размещения и оценки охвата действует [ADR-0006](adr/0006-single-domain.md). Указанная ниже историческая схема из четырёх доменов заменена одним доменом с семью поддоменами.
**Целевой VPS:** около $6/месяц

---

# 1. Назначение

Платформа должна решить две разные задачи.

### Задача A. Наблюдение

Надёжно измерять машинный трафик на сети тестовых сайтов:

* какие автоматические клиенты приходят;
* к каким страницам;
* как часто;
* какие представления контента запрашивают;
* какие технические возможности демонстрируют;
* возвращаются ли они;
* как разные machine-facing механизмы влияют на crawling.

### Задача B. Подготовка Compute-for-Content

Создать инфраструктурный фундамент для последующего эксперимента:

[
\text{crawler}
\rightarrow
\text{work offer}
\rightarrow
\text{useful work}
\rightarrow
\text{proof}
\rightarrow
\text{content access}
]

При этом наблюдательная система должна быть полностью полезна сама по себе и не зависеть от готовности C4C.

---

# 2. Что именно проверяет эксперимент

Необходимо разделять три разных уровня утверждений.

## 2.1. Исследование доменов

Три контентных сайта позволяют получить **три независимых case study**, но не являются статистической репликацией.

Если:

```text
evergreen → domain A
live data → domain B
archive → domain C
```

то наблюдаемое различие может происходить одновременно из-за:

* темы;
* качества конкретного корпуса;
* возраста домена;
* случайной истории crawling;
* внешних ссылок;
* конкуренции;
* структуры запросов;
* скорости появления контента;
* доверия поисковых систем к домену.

Поэтому запрещена формулировка:

> «Три сайта позволяют отделить влияние архитектуры от влияния темы».

Корректная формулировка:

> **Три сайта позволяют проверить воспроизводимость поведения платформы в трёх разных содержательных средах и получить несколько независимых практических кейсов.**

Причинные выводы о machine-facing архитектуре делаются прежде всего **внутри каждого сайта** посредством рандомизированных page-level treatments.

---

# 3. Рекомендуемая топология

Начальная конфигурация сохраняется:

[
\boxed{4\ зарегистрированных\ домена}
]

из них:

```text
1 domain  → платформа
3 domains → контентные case study
```

## 3.1. Platform domain

```text
c4c-lab.tld
api.c4c-lab.tld
dash.c4c-lab.tld
```

Назначение:

| Host               | Функция                   |
| ------------------ | ------------------------- |
| `c4c-lab.tld`      | документация эксперимента |
| `api.c4c-lab.tld`  | observer/C4C API          |
| `dash.c4c-lab.tld` | закрытая аналитика        |

## 3.2. Content domains

Для каждого:

```text
content-a.tld
agent.content-a.tld
www.content-a.tld
```

Аналогично B и C.

`www.` выполняет только прямой permanent redirect на canonical apex-host.

## 3.3. Итог

```text
4 registered domains

9 active hostnames:
  3 platform hosts
  3 canonical content hosts
  3 agent hosts

3 additional www redirect aliases
```

`agent.` является отдельным экспериментальным каналом, а не отдельным сайтом в статистическом смысле.

---

# 4. Почему пока именно три контентных домена

Один домен достаточно хорош для проверки кода, но плохо показывает, переносится ли результат на другие типы информационного ресурса.

Десять и более доменов создают обратную проблему:

* растёт стоимость контента;
* каждый домен становится слабее;
* появляются новые confounders;
* сложнее контролировать качество;
* диагностика ухудшается;
* становится непонятно, что именно вызвало изменение crawling.

Поэтому три сайта — компромисс между:

[
\text{наблюдаемостью}
]

и

[
\text{операционной сложностью}
]

Но они рассматриваются как **три кейса**, а не три статистически эквивалентные реплики.

---

# 5. Структура контентного корпуса

Для более корректного распределения treatments предыдущие 75 экспериментальных страниц заменяются на 72.

На каждом сайте:

```text
1  home
4  thematic hubs
72 experimental content pages
4  trust / methodology pages
--------------------------------
81 indexable URL
```

На трёх сайтах:

[
81\times3=243
]

индексируемых URL.

Из них:

[
72\times3=216
]

экспериментальных страниц.

---

# 6. Почему 72 страницы на сайт

Корпус строится как:

[
4\ hubs
\times
3\ complexity\ tiers
\times
6\ pages
========

72
]

Получается 12 strata на сайт.

Каждый stratum содержит шесть сопоставимых страниц:

```text
2 → Base Package
2 → Machine Package
2 → Gateway Package
```

Следовательно, на каждом сайте:

```text
24 Base
24 Machine
24 Gateway
```

А по всей сети:

```text
72 Base
72 Machine
72 Gateway
```

Это даёт значительно более чистое распределение, чем простой hash всех страниц без учёта их свойств.

---

# 7. Предварительная оценка сложности страницы

Treatment назначается **после подготовки содержания, но до публикации**.

Используются только pre-treatment характеристики.

Например:

```text
source text length
number of sections
number of tables
number of source references
media count
```

После этого страницы внутри каждого hub делятся на:

```text
LOW
MEDIUM
HIGH
```

по приблизительной структурной сложности.

Treatment не может влиять на complexity score.

---

# 8. Стратифицированная рандомизация

Единица блока:

```text
site_id
× hub_id
× complexity_tier
× publication_batch
```

В baseline:

```text
publication_batch = baseline-01
```

В каждом блоке имеется шесть страниц.

Алгоритм:

```text
1. Получить stable page IDs.
2. Отсортировать.
3. Применить seeded shuffle.
4. Первые 2 → A.
5. Следующие 2 → B.
6. Последние 2 → C.
```

Seed фиксируется в:

```text
experiments.yaml
```

Assignment сохраняется до публичной публикации и далее является immutable.

---

# 9. Treatment packages

Первый эксперимент **не пытается определить эффект каждого отдельного machine-механизма**.

Он сравнивает именно пакеты.

Это должно быть явно отражено во всех отчётах.

---

## 9.1. Package A — Base

Canonical HTML содержит:

* SSR;
* полный основной текст;
* self-canonical;
* JSON-LD;
* sitemap;
* RSS/Atom;
* server-rendered links;
* stable anchors;
* авторство;
* даты;
* источники.

Нет специальных alternate machine representations.

---

## 9.2. Package B — Machine Package

Включает всё из A плюс согласованный пакет:

```text
Markdown representation
JSON representation
Evidence API
alternate Link discovery
machine-readable source metadata
```

Результат B против A интерпретируется только как:

> **эффект Machine Package целиком.**

Запрещено делать вывод:

> «Markdown улучшил crawling»

только потому, что B оказался сильнее A.

---

## 9.3. Package C — Gateway Package

Включает всё из B плюс:

```text
agent.<domain>
C4C discovery manifest
capability endpoint
shadow work-offer infrastructure
```

Результат C против B означает:

> **эффект Gateway Package целиком.**

Он не доказывает эффект `agent.` hostname, manifest или capability endpoint по отдельности.

---

# 10. llms.txt выносится из основных packages

`llms.txt` не входит ни в B, ни в C как обязательная часть treatment.

Он становится **отдельным исследовательским механизмом**.

Для Google Search он не рассматривается как SEO/GEO requirement.

В этом проекте:

```text
llms.txt = experimental discovery surface
```

а не:

```text
llms.txt = required search optimization
```

Это является явным project-specific override соответствующего обязательного требования из общего SEO/GEO Guide.

Решение авторизовано для данной экспериментальной платформы.

CI проверяет `llms.txt` только тогда, когда соответствующий experiment flag включён.

---

# 11. Изолированные factor experiments

После основного package experiment отдельные механизмы изучаются самостоятельно.

Например:

### Experiment F1

```text
llms.txt inclusion
vs
no llms.txt inclusion
```

### Experiment F2

```text
HTTP Link alternate
vs
no Link alternate
```

### Experiment F3

```text
Markdown endpoint discoverable
vs
Markdown endpoint not explicitly linked
```

### Experiment F4

```text
Evidence API discovery
vs
no Evidence API discovery
```

### Experiment F5

```text
agent subdomain
vs
same-origin /machine/ path
```

По возможности такие эксперименты проводятся **на новых страницах**.

Не рекомендуется постоянно переключать уже проиндексированные страницы между treatments из-за carry-over effects.

---

# 12. Baseline-публикация

Предыдущая схема:

```text
Day 0
Day 14
Day 28
```

при 28-дневном baseline отменяется.

Она давала разным страницам разное exposure time.

---

# 13. Основная схема baseline

Все страницы baseline-корпуса готовятся заранее.

До Day 0 они доступны только в staging.

На Day 0 одновременно публикуются:

[
243\ indexable\ URL
]

После этого начинается:

[
\boxed{28\ полных\ дней\ baseline}
]

Каждая экспериментальная страница получает одинаковый максимальный observation window.

---

# 14. Допустимый fallback: staged publication

Если невозможно опубликовать весь корпус одновременно:

```text
Wave 1 → Day 0
Wave 2 → Day 14
Wave 3 → Day 28
```

тогда baseline заканчивается не на Day 28, а:

[
\boxed{Day\ 56}
]

чтобы каждая wave имела минимум 28 дней наблюдения.

В таком эксперименте `publication_batch` обязательно входит в stratification и analysis model.

---

# 15. Наблюдательная единица

Сырой HTTP-request перестаёт быть основной экспериментальной единицей.

Основная единица:

[
\boxed{
(provider_agent,\ page,\ observation_window)
}
]

Например:

```text
OAI-SearchBot
× page-0174
× baseline-2026-08
```

HTTP requests остаются исходными событиями и диагностическими данными.

---

# 16. Почему request count вторичен

Следующие два случая нельзя считать эквивалентными:

### Случай A

```text
1 provider
1 page
1000 requests
```

### Случай B

```text
10 providers
100 pages
1000 requests
```

Поэтому отчёт должен одновременно показывать:

```text
requests
provider-page observations
providers
pages reached
repeat observations
```

---

# 17. Provider и Agent

Необходимо разделить компанию и конкретный crawler.

Пример:

```text
Provider: OpenAI

Agents:
  OAI-SearchBot
  GPTBot
  ChatGPT-User
```

В модели данных:

```text
provider
  └── agents[]
```

Основная идентичность:

```text
provider_agent_id
```

а не только:

```text
provider_id
```

---

# 18. Endpoint fingerprint — не bot identity

Связка:

```text
IP + User-Agent
```

описывает конкретную наблюдаемую сетевую точку.

Она называется:

```text
endpoint_fingerprint
```

и не считается отдельным ботом.

Один provider может:

* менять IP;
* использовать тысячи IP;
* использовать один User-Agent на большом кластере.

---

# 19. Identity fields

Каждое классифицированное наблюдение должно включать:

```text
provider_identity
provider_agent_id
identity_confidence

endpoint_fingerprint
fingerprint_version
key_epoch
```

`identity_confidence`:

```text
CRYPTOGRAPHIC
VERIFIED_CIDR
VERIFIED_DNS
CLAIMED_ONLY
BEHAVIORAL
UNKNOWN
```

---

# 20. Fingerprint rotation

Нельзя одновременно требовать:

* частой HMAC key rotation;
* rolling 30-day identity analysis;

и не иметь механизма связывания эпох.

Используется dual-epoch transition.

При смене ключа:

```text
epoch N
→
epoch N+1
```

в течение переходного окна request получает:

```text
current_fingerprint
previous_epoch_bridge_fingerprint
```

Предыдущий ключ уничтожается после окончания разрешённого overlap.

Таким образом rolling 30-day endpoint metrics можно корректно считать через одну границу epoch.

Long-term provider metrics при этом опираются прежде всего на:

```text
verified provider_agent_id
```

---

# 21. Два обязательных класса событий

Исходное событие edge не содержит bot classification.

Это принципиальное правило.

---

# 22. edge_request_event.v1

Создаётся непосредственно edge-сервером.

Пример:

```json
{
  "schema": "edge_request_event.v1",
  "requestId": "req-123",
  "timestamp": "2026-08-19T12:00:00Z",

  "siteId": "site-a",
  "hostname": "content-a.tld",

  "method": "GET",
  "httpVersion": "HTTP/2",
  "path": "/article/example",

  "routeClass": "content_html",
  "representation": "html",

  "status": 200,
  "responseBytes": 41822,
  "latencyMs": 31,

  "userAgent": "...",

  "experimentId": "machine-packages-v1",
  "cohort": "B",

  "edgePolicyVersion": "2026-08-19.1"
}
```

Чувствительные network-поля хранятся отдельно в private sidecar.

Никаких:

```text
verifiedProvider
automationClass
verificationMethod
```

в исходном edge event нет.

---

# 23. classification_event.v1

Создаётся только classifier/verifier после обработки edge event.

```json
{
  "schema": "classification_event.v1",

  "requestId": "req-123",

  "classifierVersion": "bot-classifier.0.4",
  "registryVersion": "2026-08-19.3",

  "claimedAgent": "OAI-SearchBot",

  "providerIdentity": "openai",
  "providerAgentId": "openai:oai-searchbot",

  "automationClass": "verified_ai_search_bot",
  "verificationMethod": "official_cidr",

  "identityConfidence": "VERIFIED_CIDR",

  "endpointFingerprint": "hmac:...",
  "fingerprintVersion": "endpoint-fp.v2",
  "keyEpoch": "2026-08",

  "classifiedAt": "2026-08-19T12:00:03Z"
}
```

---

# 24. Source of truth

Необходимо различать три уровня истины.

## 24.1. Edge truth

Что реально произошло на HTTP-edge:

```text
edge_request_event
```

## 24.2. Classification truth

Что конкретная версия classifier решила относительно запроса:

```text
classification_event
```

## 24.3. Analytical truth

Полученные из событий агрегаты:

```text
provider_page_observation
daily_metrics
experiment_metrics
```

Aggregates никогда не заменяют исходные события внутри retention window.

---

# 25. Retention

Рекомендуемая политика:

| Слой                                  |                                   Срок |
| ------------------------------------- | -------------------------------------: |
| Raw edge JSONL                        | 7 дней после подтверждённого ingestion |
| Exact source IP encrypted sidecar     |                                30 дней |
| Raw headers, если нужны               |                                 7 дней |
| Normalized request facts online       |                                90 дней |
| Sanitized compressed event archive    |                             12 месяцев |
| Classification events                 |                     минимум 12 месяцев |
| Experiment assignments                |                              бессрочно |
| Experiment exposure events            |                              бессрочно |
| Provider registry versions            |                              бессрочно |
| Aggregated provider-page observations |            бессрочно для срока проекта |
| Daily metrics                         |        бессрочно или по storage policy |

---

# 26. Граница переклассификации

### Полная переклассификация

Включающая:

* новый CIDR registry;
* reverse DNS;
* IP-derived provider verification;

возможна только:

[
\boxed{30\ дней}
]

пока сохраняется точный encrypted source IP.

### Частичная переклассификация

По:

* User-Agent;
* route behavior;
* endpoint fingerprint;
* сохранённому prefix;
* historical registry;

возможна до срока хранения normalized archive.

### После удаления request-level archive

Доступны только:

* ранее созданные classification events;
* provider-page observations;
* aggregates.

Это ограничение должно быть явно указано в dashboard.

---

# 27. Route taxonomy

Каждый request должен получить `routeClass`.

Минимальный registry:

```text
content_html
content_markdown
content_json
evidence_api

c4c_manifest
c4c_offer
c4c_proof
c4c_grant

discovery_robots
discovery_sitemap
discovery_feed
discovery_llms

asset
probe
health
admin
unknown
```

Это необходимо, чтобы обычный image request не считался content crawling.

---

# 28. Content request

`content_request`:

```text
method ∈ {GET, HEAD}
AND
routeClass ∈ {
  content_html,
  content_markdown,
  content_json,
  evidence_api
}
```

`robots.txt`, sitemap, images, CSS, JS, probe и health-check в этот показатель не входят.

---

# 29. Qualified machine request

Для C4C требуется более узкое определение.

Запрос квалифицирован, если:

```text
automation = verified
    OR automation_confidence >= configured threshold

AND method ∈ {GET, HEAD}

AND route is work_eligible

AND request is not internal test

AND request is not probe

AND request is not asset

AND request is not health-check

AND request has not already consumed an applicable free quota

AND request was not produced solely by safety retry logic
```

Таким образом:

[
QualifiedMachineRequest
\neq
AllBotRequests
]

---

# 30. Coverage

Denominator фиксируется на начало observation window.

[
Coverage_{p,w}
==============

\frac{
|\text{eligible pages requested by provider }p|
}{
|\text{pages published before window start}|
}
]

Страница, опубликованная внутри окна, не увеличивает denominator этого окна.

Для staged publication используется отдельная age-normalized analysis.

---

# 31. Machine Representation Adoption

Считать по HTTP requests нельзя: показатель способен превышать 100%.

Используется provider-page unit.

[
MachineAdoption
===============

\frac{
|{(provider,page): machine\ representation\ requested}|
}{
|{(provider,page): machine\ representation\ eligible}|
}
]

Каждая пара учитывается максимум один раз на observation window.

Следовательно:

[
0\le MachineAdoption\le1
]

---

# 32. Repeat metrics

Основная метрика:

[
RepeatProviderPageRate
======================

\frac{
ProviderPagePairsSeenOn\ge2DistinctDays
}{
AllProviderPagePairs
}
]

Дополнительно:

```text
ProviderReturnRate
PageRecrawlRate
EndpointReturnRate
```

Endpoint metrics маркируются как approximate.

---

# 33. Experiment exposure

Treatment assignment не означает, что crawler реально увидел feature.

Необходимо отдельное событие:

```text
experiment_exposure_event
```

Пример:

```json
{
  "requestId": "req-123",
  "experimentId": "machine-packages-v1",
  "pageId": "page-45",
  "treatmentId": "gateway-package",
  "exposureKind": "content_response",
  "providerAgentId": "openai:oai-searchbot",
  "exposedAt": "..."
}
```

Для отдельного механизма:

```text
llms_listing_exposure
alternate_link_exposure
machine_endpoint_exposure
gateway_offer_exposure
```

---

# 34. Capability probe

Capability POST нельзя принимать как самостоятельное доказательство.

Каждому probe response предшествует выдача:

```text
single-use capability token
```

Token содержит либо криптографически связывает:

```text
request_id
site_id
page_id
experiment_id
issued_at
expires_at
jti
```

TTL:

```text
5–10 minutes
```

Token атомарно помечается использованным после первого валидного POST.

---

# 35. Capability levels

## Level 0 — fetch

Клиент запросил HTML.

## Level 1 — JS asset fetch

Клиент скачал probe script.

Это **не означает**, что JavaScript был выполнен.

## Level 2 — JS execution

Клиент вернул корректный one-time token.

## Level 3 — WASM execution

Выдаётся небольшой random challenge.

WASM-функция должна вернуть проверяемый deterministic result.

## Level 4 — WebGPU execution

Исполняется минимальный compute shader с server challenge.

Результат проверяется сервером.

## Level 5 — Native C4C

Клиент выполняет подписанную protocol capability negotiation.

---

# 36. Capability trust

Даже успешный probe не доказывает, что:

* provider всегда поддерживает capability;
* все его workers одинаковы;
* capability будет доступна на следующем запросе;
* client позволит длительную работу.

Поэтому хранится:

```text
capabilityEvidence:
  SELF_REPORTED
  TOKEN_BOUND_EXECUTION
  VERIFIED_MINIMAL_COMPUTE
  NATIVE_PROTOCOL
```

Capability observation относится прежде всего к:

```text
request/session/endpoint
```

а не автоматически ко всему provider.

---

# 37. At-least-once ingestion

JSONL tailer обязан обеспечивать формальный at-least-once delivery.

Для каждого log-файла хранится:

```text
file_id
device_id
inode
generation
path
current_offset
last_committed_offset
eof_seen
fully_ingested_at
```

---

# 38. Нормальный ingestion flow

```text
1. Read complete JSON line.
2. Record file ID and ending byte offset.
3. Validate schema.
4. Begin SQLite transaction.
5. INSERT edge event.
6. INSERT or update ingestion checkpoint.
7. Commit.
8. Only after commit advance durable cursor.
```

`request_id` имеет UNIQUE constraint.

Повторная доставка:

```text
ON CONFLICT(request_id)
→ no duplicate event
→ delivery considered acknowledged
```

---

# 39. Rotation

Tailer должен корректно обрабатывать:

### rename + create

Старый file descriptor читается до EOF.

Новый inode получает новую generation.

### copytruncate

Если:

```text
file_size < committed_offset
```

создаётся новая generation для того же path.

Тихий сброс offset запрещён.

---

# 40. SQLite lock

Если database возвращает `BUSY/LOCKED`:

```text
cursor не двигается
```

Используется bounded exponential retry с jitter.

После достижения retry limit событие не теряется: чтение source file приостанавливается.

---

# 41. Dead-letter

Невалидный event:

```text
не игнорируется
```

Он записывается в:

```text
ingestion_dead_letter
```

с:

```text
file_id
offset
raw_line_hash
error
received_at
```

Только после durable dead-letter write cursor может двигаться дальше.

---

# 42. Bounded queue

Memory queue имеет фиксированный предел.

Например:

```text
10 000 events
```

При заполнении:

```text
tailer stops reading
```

а не удаляет старые элементы.

Сам JSONL-файл является durable backlog.

---

# 43. Reconciliation

Для каждого log generation:

```text
lines_seen
events_inserted
duplicates_seen
dead_lettered
```

должно выполняться:

[
linesSeen
=========

inserted
+
duplicates
+
deadLetters
]

Это позволяет действительно проверять обещание:

```text
event loss < 0.01%
```

---

# 44. Safety против log flooding

Direct-origin baseline нельзя запускать без safety layer.

Минимальные ограничения:

```text
max request line length
max header size
max User-Agent length
max request body size
connection timeout
per-source connection cap
machine-endpoint rate limit
probe endpoint rate limit
global emergency request ceiling
```

Crawler experiment не является основанием позволять любому адресу бесконечно генерировать logs.

---

# 45. Disk safety thresholds

Рекомендуемые уровни:

### <70%

Normal.

### 70%

Warning.

### 80%

Отключаются необязательные probes и debug logging.

### 85%

Ужесточается rate limit для:

```text
unknown automation
agent endpoints
probe endpoints
```

### 90%

Включается emergency bot protection.

### 95%

Необязательные machine endpoints переводятся в fail-closed режим.

Canonical content для людей и verified search crawler сохраняется в максимально возможном объёме.

---

# 46. Safety events

Любое защитное вмешательство генерирует:

```text
safety_action_event
```

Например:

```json
{
  "action": "unknown_bot_rate_limit",
  "startedAt": "...",
  "endedAt": "...",
  "reason": "disk_usage_86_percent",
  "policyVersion": "safety.v2"
}
```

Таким образом защита **не может незаметно изменить эксперимент**.

Периоды emergency protection маркируются в аналитике.

---

# 47. Throttled requests

Dashboard отдельно показывает:

```text
served requests
throttled requests
rejected requests
network-level drops
```

Если часть защиты выполняется firewall, его counters периодически импортируются в Observer.

---

# 48. Обновлённая модель данных

## sites

```text
id PK
public_hostname UNIQUE
agent_hostname UNIQUE
topic_type
status
created_at
```

---

## pages

```text
id PK
site_id FK

stable_id UNIQUE within site
canonical_path

hub_id
page_type

complexity_tier
publication_batch

published_at
content_modified_at

experiment_id
treatment_id
```

Индекс:

```text
(site_id, published_at)
(experiment_id, treatment_id)
```

---

## providers

```text
id PK
name UNIQUE
status
```

---

## agents

```text
id PK
provider_id FK

canonical_name
purpose
user_agent_pattern

status
```

Unique:

```text
(provider_id, canonical_name)
```

---

# 49. Registry sources

## provider_registry_sources

```text
id PK

provider_id
agent_id nullable

source_url
source_hash

retrieved_at
valid_from
valid_to

http_status
schema_version
status
```

## provider_network_ranges

```text
registry_source_id FK

provider_id
agent_id nullable

cidr
ip_version
```

Unique:

```text
(registry_source_id, cidr, agent_id)
```

Это позволяет ответить:

> Откуда именно система взяла утверждение, что этот IP принадлежал данному provider в конкретный момент времени?

---

# 50. request_facts

```text
request_id PK

timestamp

site_id
page_id nullable

hostname
method
http_version

path_normalized
route_class
representation

status
response_bytes
latency_ms

normalized_user_agent

experiment_id nullable
cohort nullable

fingerprint_version nullable
key_epoch nullable
endpoint_fingerprint nullable

edge_policy_version
```

Основные индексы:

```text
(timestamp)
(site_id, timestamp)
(page_id, timestamp)
(route_class, timestamp)
(experiment_id, cohort, timestamp)
```

---

# 51. request_private

Отдельная таблица/sidecar:

```text
request_id PK
encrypted_source_ip
encryption_key_epoch
created_at
expires_at
```

Retention:

```text
30 days
```

Она не используется dashboard напрямую.

---

# 52. classification_events

```text
id PK

request_id FK

classifier_version
registry_version

claimed_agent

provider_id nullable
agent_id nullable

automation_class
verification_method
identity_confidence

classified_at
```

Unique:

```text
(
  request_id,
  classifier_version,
  registry_version
)
```

---

# 53. experiment_assignments

```text
experiment_id
page_id

stratum_id
treatment_id

randomization_seed_version
assigned_at
```

Unique:

```text
(experiment_id, page_id)
```

Assignment immutable.

---

# 54. experiment_exposure_events

```text
id PK

request_id
experiment_id
page_id

provider_id nullable
agent_id nullable

treatment_id
exposure_kind
exposed_at
```

Unique idempotency key строится из:

```text
request_id
+ experiment_id
+ exposure_kind
```

---

# 55. capability_observation_events

```text
id PK

probe_token_id UNIQUE
source_request_id

site_id
page_id

endpoint_fingerprint

javascript
wasm
web_workers
shared_array_buffer
webgpu

evidence_level

observed_at
```

---

# 56. ingestion_files

```text
id PK

device_id
inode
generation

path

first_seen_at
last_committed_offset

eof_seen
fully_ingested_at
```

Unique:

```text
(device_id, inode, generation)
```

---

# 57. ingestion_dead_letters

```text
id PK

ingestion_file_id
byte_offset

raw_hash
error_code
error_message

created_at
resolved_at nullable
```

---

# 58. aggregation_runs

```text
id PK

aggregation_type
window_start
window_end

input_watermark
started_at
completed_at

status
version
```

Aggregates всегда имеют явную версию algorithm.

---

# 59. provider_page_observations

Это основной аналитический слой.

```text
window_id

provider_id
agent_id
page_id

treatment_id

first_seen_at
last_seen_at

request_count
content_request_count
machine_rep_request_count

distinct_active_days

machine_rep_seen
gateway_seen
offer_seen
```

Unique:

```text
(window_id, provider_id, agent_id, page_id)
```

---

# 60. Retention таблиц

| Таблица                         |                       Retention |
| ------------------------------- | ------------------------------: |
| `request_private`               |                         30 дней |
| `request_facts` online          |                         90 дней |
| sanitized archive               |                      12 месяцев |
| `classification_events`         |                     ≥12 месяцев |
| `experiment_assignments`        |                       permanent |
| `experiment_exposure_events`    |                       permanent |
| `capability_observation_events` |                     ≥12 месяцев |
| `provider_registry_sources`     |                       permanent |
| `provider_network_ranges`       |                       permanent |
| `provider_page_observations`    |                       permanent |
| `aggregation_runs`              |                       permanent |
| `ingestion_dead_letters`        | до разрешения + audit retention |

---

# 61. Dashboard

Основные разделы:

```text
/overview
/sites
/pages
/providers
/agents
/provider-page
/experiments
/exposures
/capabilities
/registries
/ingestion
/safety
/system
```

---

# 62. Главный экран эксперимента

Показывает не только requests.

Например:

```text
Verified provider-agents:              7
Eligible pages:                      216
Provider-page observations:          483
Pages reached by >=1 verified bot:   121
Pages reached by >=2 providers:       64

Base observations:                   158
Machine observations:                169
Gateway observations:                156
```

Далее уже:

```text
HTTP requests
bandwidth
latency
```

как вторичные показатели.

---

# 63. Package comparison

Для каждого сайта результат показывается отдельно:

```text
Site A:
  Base
  Machine
  Gateway

Site B:
  Base
  Machine
  Gateway

Site C:
  Base
  Machine
  Gateway
```

После этого допускается pooled descriptive analysis с:

```text
site
hub
complexity tier
```

как stratification variables.

Но вывод:

> «Gateway повышает crawling вообще»

не делается только на основании трёх доменов.

---

# 64. Критерий негативного влияния

Для новых доменов термин:

```text
de-indexing
```

обычно некорректен, поскольку страницы могли ещё не быть индексированы.

Используется:

```text
adverse discovery/indexation delta
```

То есть сравниваются внутри одного сайта:

* crawl coverage;
* discovery lag;
* Search Console discovered/indexed state;
* recrawl;
* provider-page reach

между Base и treatment.

---

# 65. Go/No-Go baseline

Предыдущий критерий:

```text
1000 verified bot requests
```

убирается.

Он слишком зависит от интенсивности одного crawler.

Baseline считается содержательным, если одновременно наблюдается достаточная **диверсификация**.

Рабочий engineering threshold:

```text
>= 3 independent verified provider-agent families

AND

>= 100 distinct verified provider-page observations

AND

machine traffic observed on >= 2 content domains

AND

>= 30 distinct experimental pages reached by verified automation
```

Это не статистический significance threshold.

Если его не удалось достичь, эксперимент не считается проваленным: baseline продлевается либо перерабатывается content acquisition strategy.

---

# 66. Критерий package experiment

Package effect анализируется только при наличии минимального числа observations в каждой группе.

Если:

```text
Base    → 100 observations
Machine → 12
Gateway → 8
```

числовое сравнение percentages не интерпретируется как убедительный эффект.

В отчёте обязательно показываются denominators.

---

# 67. Revised timeline

## Stage 0 — preparation

```text
Days -14 … -1
```

* VPS;
* observer;
* registry;
* all 216 experimental pages;
* stratification;
* assignment freeze;
* staging verification.

## Day 0

Одновременная публикация baseline corpus.

## Days 0–27

```text
BASELINE
```

Никакого work requirement.

## Day 28

Baseline freeze и отчёт.

## Days 28–41

```text
CAPABILITY EXPERIMENT
```

## Days 42–55

```text
SHADOW GATEWAY
```

## Day 56+

Отдельные factor experiments и dummy C4C.

---

# 68. C4C rollout

Режимы:

```text
OFF
OBSERVE
SHADOW
OFFER_OPTIONAL
REQUIRE_WORK
DENY
```

Baseline:

```text
OFF / OBSERVE
```

После baseline:

```text
SHADOW
```

Только после controlled proof:

```text
OFFER_OPTIONAL
```

`REQUIRE_WORK` не применяется к canonical HTML до отдельного experiment approval.

---

# 69. Связь с MiningAdapter

Observer не должен знать детали mining.

Поток:

```text
qualified machine access
        ↓
C4C Gateway
        ↓
Work Broker
        ↓
Adapter
        ↓
Proof
        ↓
Ledger
```

Observer только получает события:

```text
offer_exposed
job_claimed
proof_submitted
proof_verified
grant_issued
grant_redeemed
```

---

# 70. Модульная схема VPS

```text
                         INTERNET
                            │
                            ▼
                       Edge Server
                            │
          ┌─────────────────┼─────────────────┐
          ▼                 ▼                 ▼
     Static sites       agent hosts         API
          │
          └──────────────┬────────────────────┘
                         │
                  edge JSONL log
                         │
                         ▼
                   Ingestion Tailer
                         │
                         ▼
                      SQLite
                         │
            ┌────────────┼─────────────┐
            ▼            ▼             ▼
       Classifier     Aggregator    Dashboard
            │
            ▼
      Verification queue

C4C Gateway = отдельный модуль
```

Остановка:

```text
Observer
Classifier
Dashboard
C4C Gateway
```

не должна останавливать static-site serving.

---

# 71. Edge software

Caddy остаётся допустимым вариантом, если production configuration обеспечивает:

* deterministic structured logging;
* bounded log rotation;
* request IDs;
* необходимые emergency limits.

Если требуемые safety limits требуют неудобных third-party extensions, разрешается выбрать Nginx.

Это должно быть зафиксировано отдельным ADR до первого публичного deployment.

Критерий выбора:

```text
надёжность и наблюдаемость
>
удобство автоматического TLS
```

---

# 72. Минимальный VPS

Исходный target:

```text
1 vCPU
2 GB RAM preferred
20 GB SSD
```

1 GB RAM допустим только после load test.

Static-first архитектура остаётся обязательной.

Обычный content request не должен запускать:

* SQL content query;
* DNS verification;
* LLM;
* mining;
* rendering;
* external API.

---

# 73. Storage budget

Для дешёвого VPS наиболее опасны не HTML pages, а:

```text
logs
indexes
raw requests
SQLite WAL
```

Поэтому monitoring должен учитывать:

```text
filesystem_used_percent
jsonl_backlog_bytes
uncommitted_log_bytes
sqlite_size
wal_size
dead_letter_count
ingestion_lag_seconds
```

---

# 74. Operational alerting

Critical:

```text
disk > 85%
ingestion lag > 60s
dead letters spike
request_id collision
SQLite corruption
registry update invalid
classification backlog > threshold
safety mode activated
event reconciliation mismatch
```

---

# 75. Обновлённый acceptance checklist

Платформа готова к baseline только если:

1. все четыре домена работают;
2. treatments стратифицированы до публикации;
3. assignment manifest заморожен;
4. все 216 experimental pages доступны одновременно;
5. edge event не содержит classification fields;
6. `request_id` уникален;
7. classification создаётся отдельным event;
8. exact-IP retention определён;
9. 30-day full-reclassification boundary документирован;
10. fingerprint имеет version и epoch;
11. provider и agent разделены;
12. endpoint fingerprint не называется bot identity;
13. route taxonomy работает;
14. assets исключены из content metrics;
15. sitemap/robots/probes исключены из content metrics;
16. provider-page observation создаётся корректно;
17. coverage denominator фиксируется на window start;
18. MachineAdoption не способен превышать 100%;
19. exposure events пишутся отдельно;
20. capability token является short-lived и one-time;
21. WASM/WebGPU claims различают self-report и execution evidence;
22. tailer переживает rename rotation;
23. tailer переживает copytruncate;
24. SQLite lock не приводит к потере cursor;
25. duplicate request не создаёт duplicate event;
26. invalid JSON попадает в dead-letter;
27. reconciliation сходится;
28. direct-origin safety limits включены;
29. safety interventions записываются;
30. disk emergency mode протестирован;
31. Observer failure не останавливает сайты;
32. C4C failure не останавливает сайты;
33. `llms.txt` не используется как обязательное SEO-условие;
34. package experiment не интерпретируется как factor experiment;
35. cross-domain differences описываются как case studies.

---

# 76. Итоговая конфигурация v0.2

## Domains

[
4
]

## Content sites

[
3
]

## Active hosts

[
9
]

## Redirect-only aliases

[
3
]

## Experimental pages

[
216
]

## Indexable pages

[
243
]

## Primary treatments

```text
Base Package
Machine Package
Gateway Package
```

## Experimental units

[
(provider_agent,\ page,\ window)
]

## Full baseline

[
28\ days
]

с одинаковым возрастом baseline-корпуса.

## Raw logs

```text
7 days
```

## Full IP-based reclassification

```text
30 days
```

## Normalized request facts

```text
90 days online
```

## Sanitized archive

```text
12 months
```

---

# 77. Что теперь реально сможет доказать пилот

После этих изменений эксперимент сможет достаточно честно отвечать на следующие вопросы.

### 1.

Приходят ли реальные автоматические клиенты на созданные информационные ресурсы?

### 2.

Какие provider-agent pairs создают этот трафик?

### 3.

Как распределяется crawling между тремя содержательными case study?

### 4.

Внутри одного домена отличается ли reach у:

```text
Base
Machine Package
Gateway Package
```

при стратифицированном назначении treatment?

### 5.

Запрашивают ли автоматические клиенты machine representations?

### 6.

Обнаруживают ли они agent endpoint и C4C manifest?

### 7.

Какие клиенты демонстрируют JS/WASM/WebGPU/native capabilities?

### 8.

Какой объём HTTP traffic реально относится к потенциально C4C-eligible requests?

### 9.

Какое количество:

```text
provider-page observations
```

можно потенциально превратить в work offers?

### 10.

После включения C4C:

```text
сколько offers
→ сколько claims
→ сколько verified work
→ какая realized value
```

---

# 78. Что пилот всё ещё не сможет доказать

Даже после всех исправлений он сам по себе не доказывает:

* что тема не влияет на crawling;
* что новый домен эквивалентен старому;
* что один конкретный machine mechanism является причиной эффекта package;
* что Google или OpenAI когда-либо внедрят C4C;
* что браузерные crawler'ы будут выполнять полезный mining;
* что сеть сайтов масштабируется линейно;
* что $6 VPS означает положительную бизнес-экономику.

Эти гипотезы требуют следующих экспериментов.

---

# 79. Следующий уровень после пилота

Если package experiment показывает интересный эффект, исследования развиваются в двух независимых направлениях.

## Track A — crawler acquisition

```text
single-factor experiments
additional content domains
replicated content archetypes
longer observation windows
external links
content freshness experiments
```

## Track B — C4C execution

```text
Dummy PoW
Native reference worker
MiningAdapter
real pool share
optional work offer
external worker
second useful-work adapter
```

Необходимо сохранять эти направления раздельными.

Можно получить:

```text
отличный crawler traffic
+
нулевую C4C acceptance
```

или:

```text
идеальный C4C protocol
+
почти никакого crawler traffic
```

Это две разные причины провала и две разные задачи разработки.

---

# 80. Финальное проектное решение

Архитектура v0.2 строится вокруг следующей последовательности:

```text
GOOD CONTENT
      ↓
RELIABLE EDGE OBSERVATION
      ↓
VERIFIED PROVIDER-AGENT CLASSIFICATION
      ↓
STRATIFIED MACHINE-DISCOVERY EXPERIMENT
      ↓
CAPABILITY OBSERVATION
      ↓
SHADOW C4C
      ↓
CONTROLLED USEFUL WORK
      ↓
EXTERNAL USEFUL WORK
```

Главным исходным активом первой версии является не количество запросов и не mining revenue.

Им становится **достоверный dataset о том, как реальные машинные клиенты взаимодействуют с различными формами публичного и machine-readable контента**.

Уже поверх этого dataset можно предметно решить:

[
\text{сколько сайтов нужно}
]

[
\text{какой контент привлекает crawler'ов}
]

[
\text{какие machine mechanisms имеют смысл}
]

[
\text{какая доля трафика C4C-eligible}
]

и только затем:

[
\boxed{
\text{может ли полезная работа crawler'ов окупить инфраструктуру}
}
]


# Центральный Control Plane лаборатории

## Назначение

Для управления всей тестовой платформой создаётся единый **Control Plane** — центральный операторский интерфейс, через который можно наблюдать за состоянием всех трёх контентных сайтов, анализировать crawler traffic, управлять экспериментами, контролировать ingestion и впоследствии следить за Compute-for-Content.

Control Plane размещается на уже предусмотренном hostname:

```text
https://dash.c4c-lab.tld
```

Центральный API:

```text
https://api.c4c-lab.tld
```

Таким образом не требуется добавлять новые домены или поддомены.

Архитектура платформы становится:

```text
                         INTERNET
                            │
          ┌─────────────────┼─────────────────┐
          │                 │                 │
          ▼                 ▼                 ▼
     content-a.tld     content-b.tld     content-c.tld
          │                 │                 │
 agent.content-a     agent.content-b     agent.content-c
          │                 │                 │
          └─────────────────┼─────────────────┘
                            │
                            ▼
                     Observation Layer
                            │
                            ▼
                    api.c4c-lab.tld
                            │
                            ▼
                    dash.c4c-lab.tld
                     CENTRAL CONTROL
```

---

# 1. Основной принцип

Control Plane является:

```text
наблюдением
+
аналитикой
+
управлением конфигурацией
+
управлением экспериментами
+
операционным мониторингом
```

Но **не является частью критического пути выдачи контента**.

Должен соблюдаться инвариант:

[
ControlPlaneDown
\not\Rightarrow
SitesDown
]

Если:

* dashboard недоступен;
* Observer остановился;
* SQLite аналитики заблокирована;
* центральный API перезапускается;

три публичных сайта продолжают отдавать:

* HTML;
* assets;
* `robots.txt`;
* sitemap;
* RSS;
* доступные machine representations.

Иными словами:

```text
Data Plane = сайты и agent endpoints

Control Plane = наблюдение и управление
```

Это разделение является обязательным.

---

# 2. Что объединяет Control Plane

Control Plane имеет единый Site Registry:

```text
site-a
site-b
site-c
```

и отображает всю систему как один объект:

```text
C4C Lab
│
├── Site A
│   ├── Public
│   └── Agent
│
├── Site B
│   ├── Public
│   └── Agent
│
├── Site C
│   ├── Public
│   └── Agent
│
├── Observer
├── Bot Registry
├── Experiments
├── Ingestion
├── Safety
└── C4C
```

При этом данные каждого сайта всегда сохраняют собственный `site_id`, поэтому агрегирование не уничтожает возможность раздельного анализа.

---

# 3. Главный Dashboard

Стартовая страница:

```text
/overview
```

должна за несколько секунд показывать состояние всей лаборатории.

Пример:

```text
C4C LAB
────────────────────────────────────────────

Sites                         3 / 3 healthy
Agent endpoints               3 / 3 healthy
Observer                      healthy
Ingestion lag                 0.8 s
Disk                          31 %
Safety mode                   NORMAL

Observation window            baseline-01
Day                           11 / 28

Verified provider-agents      8
Provider-page observations    537
Experimental pages reached    129 / 216
Machine representation pairs  74
Capability executions         12

Requests today                18,492
Verified machine requests      2,104
Unknown automation             3,922

────────────────────────────────────────────

Site A       182 provider-page observations
Site B       241
Site C       114
```

Основная информация должна показываться через **экспериментально значимые показатели**, а raw HTTP request count остаётся вторичной метрикой.

---

# 4. Карточки сайтов

На центральном экране располагается карточка каждого сайта.

Например:

```text
SITE A — Evergreen Reference

Status              HEALTHY
Public host          content-a.tld
Agent host           agent.content-a.tld

Published pages      81
Experimental pages   72
Reached pages        48
Verified agents      6

Provider-page obs.   182

Base                 59
Machine              67
Gateway              56

Last verified bot    OAI-SearchBot — 2 min ago
```

Клик открывает:

```text
/sites/site-a
```

---

# 5. Сводное сравнение трёх сайтов

Отдельный экран:

```text
/sites/compare
```

показывает:

| Показатель                          | Site A | Site B | Site C |
| ----------------------------------- | -----: | -----: | -----: |
| Experimental pages                  |     72 |     72 |     72 |
| Reached pages                       |     48 |     57 |     36 |
| Provider-agent families             |      6 |      7 |      4 |
| Provider-page observations          |    182 |    241 |    114 |
| Repeat observations                 |     61 |     93 |     27 |
| Machine representation observations |     31 |     34 |      9 |
| Median discovery lag                |    ... |    ... |    ... |

Такой экран предназначен для **описательного сравнения case studies**.

Он не должен автоматически делать причинный вывод:

```text
Site B лучше, потому что live data
```

Панель должна явно маркировать:

```text
Cross-site comparison = descriptive
```

---

# 6. Экран Experiments

Route:

```text
/experiments
```

Показывает все эксперименты:

```text
machine-packages-v1
llms-discovery-v1
capability-v1
shadow-c4c-v1
```

Для каждого:

```text
Status
Start
End
Observation window
Sites
Pages
Treatments
Exposure count
Provider-page observations
Data quality
```

---

# 7. Карточка текущего эксперимента

Например:

```text
Machine Packages v1

Status: RUNNING
Day: 11 / 28

Pages:
Base       72
Machine    72
Gateway    72

Observed provider-page units:

Base       158
Machine    169
Gateway    156
```

Ниже данные обязательно разделяются по сайтам:

```text
             Base   Machine   Gateway

Site A        51       68        63
Site B        72       70        99
Site C        35       31        25
```

Это предотвращает ситуацию, когда агрегированный эффект полностью объясняется одним доменом.

---

# 8. Data Quality

У каждого эксперимента должен быть отдельный блок:

```text
DATA QUALITY
```

Например:

```text
Provider diversity          OK
Treatment balance           OK
Observation windows         OK
Ingestion completeness      99.998 %
Safety interventions        0
Unknown classification      8.2 %
Pages without exposure      37
```

Если данные недостаточны:

```text
RESULT STATUS:
INSUFFICIENT DATA
```

а не автоматически:

```text
NO EFFECT
```

---

# 9. Provider Center

Route:

```text
/providers
```

Список:

```text
Google
Microsoft
OpenAI
Perplexity
Common Crawl
Yandex
Anthropic
...
```

Для provider отображается дерево:

```text
OpenAI
│
├── OAI-SearchBot
├── GPTBot
└── ChatGPT-User
```

---

# 10. Provider detail

Например:

```text
/providers/openai
```

Показывает:

```text
Verified requests
Provider-page observations
Distinct pages
Sites reached
First seen
Last seen
Active observation days
Repeat rate
```

Раздельно:

```text
OAI-SearchBot
GPTBot
ChatGPT-User
```

Ни один экран не должен объединять их под общую метрику «OpenAI bot», если различие agent имеет значение.

---

# 11. Crawler activity timeline

Для provider-agent:

```text
OpenAI / OAI-SearchBot

Day 1      4 pages
Day 2      17
Day 3      6
...
```

Дополнительно:

```text
Site A
Site B
Site C
```

Это позволяет видеть:

* discovery burst;
* регулярное recrawl;
* исчезновение crawler;
* реакцию на публикацию;
* обращение к machine endpoints.

---

# 12. Page Explorer

Route:

```text
/pages
```

Позволяет выбрать страницу и увидеть:

```text
Page ID
Site
Hub
Complexity
Treatment
Publication date
```

и:

```text
Providers seen
Agents seen
First crawl
Last crawl
Number of active days
Representations requested
Experiment exposures
Capability observations
```

---

# 13. Provider × Page Matrix

Очень полезный экран:

```text
/provider-page
```

Матрица:

|               | Page 1 | Page 2 | Page 3 | ... |
| ------------- | -----: | -----: | -----: | --: |
| Googlebot     |      ✓ |      ✓ |      — |     |
| OAI-SearchBot |      ✓ |      — |      ✓ |     |
| GPTBot        |      — |      ✓ |      — |     |
| PerplexityBot |      ✓ |      ✓ |      ✓ |     |

Цвет/значение клетки отражает:

```text
not seen
seen once
seen repeatedly
machine representation used
gateway discovered
```

Именно эта матрица визуализирует основную аналитическую единицу платформы:

[
(provider_agent,page)
]

---

# 14. Bot Verification Center

Route:

```text
/verification
```

Показывает:

```text
VERIFIED_CIDR
VERIFIED_DNS
CRYPTOGRAPHIC
CLAIMED_ONLY
BEHAVIORAL
UNKNOWN
```

Отдельный блок:

```text
Spoofed / failed verification
```

Например:

```text
User-Agent: Googlebot
Source: unknown VPS ASN
DNS verification: failed
Requests: 782
```

Такой клиент не входит в статистику verified Googlebot.

---

# 15. Registry Center

Route:

```text
/registries
```

Управляет:

* providers;
* agents;
* CIDR feeds;
* verification methods;
* bot policies;
* experiment registry;
* site registry.

Для каждого внешнего registry source:

```text
Provider
Source URL
Last retrieved
Source hash
Valid from
Valid to
Status
```

---

# 16. Registry history

Нельзя только показывать текущую версию.

Нужна история:

```text
2026-08-19.1
2026-08-20.1
2026-08-22.1
```

С возможностью посмотреть diff:

```diff
+ 192.0.2.0/24
- 198.51.100.0/24
```

Это необходимо для аудита исторической классификации.

---

# 17. Ingestion Center

Route:

```text
/ingestion
```

Показывает:

```text
JSONL files active
Last committed offset
Backlog bytes
Ingestion lag
Events/sec
Duplicates
Dead letters
SQLite lock retries
```

Пример:

```text
Edge log generation #431

Lines seen          1,483,120
Inserted            1,482,961
Duplicates                151
Dead letters                 8

Reconciliation       OK
```

Проверяется инвариант:

[
seen
====

inserted
+
duplicates
+
deadLetters
]

---

# 18. Dead Letter Queue

Route:

```text
/ingestion/dead-letter
```

Для каждой ошибки:

```text
timestamp
file
offset
raw hash
schema error
```

Оператор может:

```text
inspect
mark resolved
retry after parser update
```

Raw malformed payload не должен автоматически отображаться в браузере без sanitization.

---

# 19. Storage Center

Route:

```text
/system/storage
```

Показывает:

```text
Disk total
Disk used
Raw JSONL
SQLite
WAL
Compressed archive
Backups
Dead letter
```

и пороги:

```text
NORMAL   <70%
WARNING  70–80%
LIMITED  80–85%
SAFETY   85–90%
CRITICAL >90%
```

---

# 20. Safety Center

Route:

```text
/safety
```

Показывает все активные ограничения:

```text
NORMAL
```

или:

```text
SAFETY MODE

Reason:
Disk usage 87%

Actions:
unknown automation rate limited
probe endpoints disabled
agent endpoints limited

Canonical search access preserved
```

---

# 21. История safety actions

```text
start
end
reason
policy
affected routes
affected provider classes
requests throttled
```

Это крайне важно для экспериментальной интерпретации.

Если Site B получил меньше crawling именно тогда, когда на нём действовал rate limit, система должна это показывать.

---

# 22. C4C Center

На этапе baseline:

```text
/c4c
```

показывает:

```text
Mode: OFF
```

Позже:

```text
OBSERVE
SHADOW
OFFER_OPTIONAL
REQUIRE_WORK
```

---

# 23. C4C Funnel

После активации:

```text
Qualified requests      12,472
Offers exposed           9,811
Offers claimed             143
Jobs completed              97
Proofs verified              94
Credits issued             94
Grants redeemed             81
```

Основные коэффициенты:

[
OfferAcceptance
===============

\frac{Claims}{Offers}
]

[
WorkCompletion
==============

\frac{VerifiedProofs}{Claims}
]

[
GrantRedemption
===============

\frac{RedeemedGrants}{VerifiedProofs}
]

---

# 24. Compute Center

После MiningAdapter:

```text
/c4c/compute
```

Показывает:

```text
adapter
worker type
work units
effective hashrate
accepted pool shares
rejected shares
stale shares
expected value
realized value
```

Раздельно:

```text
Controlled workers
External workers
```

Нельзя смешивать их в одну цифру.

---

# 25. Economics Center

Route:

```text
/c4c/economics
```

Показывает:

```text
VPS cost                 $6.00
Domains equivalent       $4.00
Direct infra total       $10.00

Expected work value       $3.72
Realized work value       $2.89
```

и:

[
NetDirectValue
==============

## RealizedWorkValue

DirectInfrastructureCost
]

Также:

```text
Value per 1,000 qualified requests
Value per completed job
Platform cost per job
```

---

# 26. System Health

Route:

```text
/system
```

Сводит:

```text
Caddy
Observer
Classifier
Registry updater
Aggregator
Dashboard
C4C Gateway
SQLite
Backups
```

Для каждого:

```text
UP
DEGRADED
DOWN
```

---

# 27. Публичные сайты не управляются непосредственно через Dashboard

Control Plane не должен превращаться в CMS, которая редактирует production-файлы напрямую.

Изменения:

```text
site configuration
bot policy
experiment definition
safety policy
```

сначала создаются как versioned configuration.

Поток:

```text
Dashboard
   ↓
create proposed change
   ↓
validate
   ↓
version
   ↓
apply
   ↓
audit event
```

---

# 28. Любое изменение через Control Plane должно быть обратимо

Для каждой управляющей операции сохраняются:

```text
actor
timestamp
previous version
new version
reason
validation result
rollback target
```

Например:

```text
Bot Policy

before:
2026-08-19.2

after:
2026-08-19.3

change:
unknown automation
OBSERVE → RATE_LIMIT
```

---

# 29. Dangerous actions

Следующие изменения требуют дополнительного подтверждения:

```text
REQUIRE_WORK activation
DENY policy
canonical hostname change
robots policy change
experiment assignment change
emergency traffic restriction
registry source removal
database purge
```

Для них используется:

```text
Preview
→ Confirm
```

---

# 30. Immutable experiment assignment

Control Plane может **показывать**:

```text
Page A → Machine Package
```

но после начала эксперимента не должен позволять просто поменять:

```text
Machine → Base
```

Если это необходимо, создаётся:

```text
new experiment version
```

или явно регистрируется protocol deviation.

---

# 31. Audit Log

Route:

```text
/audit
```

Append-only события:

```text
login
configuration proposed
configuration applied
configuration rolled back
experiment started
experiment stopped
safety action
registry update
C4C mode change
backup restore
manual reclassification
```

Существующее событие не редактируется.

---

# 32. Reports

Control Plane должен автоматически формировать отчёты.

Например:

```text
Daily Operations Report
Weekly Crawler Report
Baseline Experiment Report
Capability Report
C4C Economics Report
```

---

# 33. Baseline Report

По завершении 28 дней:

```text
Observation period
Data completeness
Safety interventions
Provider diversity
Provider-page coverage
Site A/B/C descriptive results
Base/Machine/Gateway results by site
Machine representation adoption
Repeat crawling
Limitations
```

Отчёт формируется из зафиксированного observation window.

---

# 34. Snapshot analysis

Чтобы показатели не менялись задним числом при новой классификации, отчёт хранит:

```text
analysis_version
classifier_version
registry_version
aggregation_version
observation_window
generated_at
```

Можно построить новую версию:

```text
baseline-report.v2
```

но предыдущая остаётся доступной.

---

# 35. Alerts

Control Plane должен уведомлять оператора минимум о:

```text
site unavailable
agent endpoint unavailable
TLS error

disk > 80%
ingestion lag > 60s
reconciliation mismatch
dead-letter spike

SQLite problem
backup failure

provider registry update failed
unusual spoof spike

safety mode activated
C4C error spike
```

На раннем MVP достаточно:

```text
dashboard alert
+
email/Telegram webhook при наличии
```

Но alerting является отдельным adapter и не должен быть связан с основной логикой.

---

# 36. Authentication

`dash.c4c-lab.tld` не является публичным.

Минимум:

```text
HTTPS
strong authentication
session expiry
CSRF protection
rate limiting
audit log
```

Предпочтительно:

```text
VPN
или
identity-aware access layer
```

---

# 37. Роли

Даже если первоначально оператор один, модель должна предусматривать:

### Owner

Все операции.

### Operator

* просмотр;
* safety controls;
* запуск уже утверждённых experiments;
* просмотр ingestion.

### Analyst

* dashboard;
* reports;
* exports;
* без изменения production policies.

### Read-only

Только просмотр.

На MVP достаточно реально реализовать:

```text
Owner
ReadOnly
```

но data model не должен предполагать одного вечного администратора.

---

# 38. Control Plane API

Dashboard работает только через центральный API:

```text
api.c4c-lab.tld
```

Например:

```text
GET /api/control/v1/overview
GET /api/control/v1/sites
GET /api/control/v1/providers
GET /api/control/v1/experiments
GET /api/control/v1/ingestion
GET /api/control/v1/safety
GET /api/control/v1/c4c
```

Изменения:

```text
POST /api/control/v1/config/preview
POST /api/control/v1/config/apply
POST /api/control/v1/config/rollback
```

---

# 39. Dashboard не читает SQLite напрямую

Архитектура:

```text
Dashboard frontend
       ↓
Control API
       ↓
application services
       ↓
aggregates / registries / config
```

Запрещено:

```text
browser
→ arbitrary SQL
```

или:

```text
dashboard frontend
→ SQLite directly
```

---

# 40. Read model

Поскольку Control Plane в основном читает статистику, он использует отдельные агрегированные представления:

```text
site_summary
provider_summary
provider_page_summary
experiment_summary
system_summary
```

Heavy analytics не выполняются на каждый UI request.

---

# 41. Central timeline

Очень полезным центральным компонентом будет общий timeline:

```text
21:02 OAI-SearchBot crawled Site B
20:58 Site C sitemap requested by Googlebot
20:51 registry openai updated
20:37 safety warning cleared
20:12 PerplexityBot first seen on Site A
19:45 ingestion checkpoint completed
```

Но это не raw log viewer — события предварительно нормализованы.

---

# 42. Общая архитектурная схема

```text
                          ┌──────────────────────┐
                          │    CONTROL PLANE     │
                          │ dash.c4c-lab.tld     │
                          └──────────┬───────────┘
                                     │
                                     ▼
                          ┌──────────────────────┐
                          │     Control API      │
                          │ api.c4c-lab.tld      │
                          └──────────┬───────────┘
                                     │
            ┌────────────────────────┼─────────────────────────┐
            │                        │                         │
            ▼                        ▼                         ▼
     Observation Data         Configuration              C4C State
            │                        │                         │
     ┌──────┴──────┐          ┌──────┴──────┐          ┌─────┴─────┐
     │             │          │             │          │           │
 Provider/Page  Ingestion   Sites       Experiments   Jobs       Ledger
     │             │          │             │          │           │
     └─────────────┴──────────┴─────────────┴──────────┴───────────┘
                                     │
                                     │ observation/control
                                     ▼
                    ┌───────────────────────────────────┐
                    │             DATA PLANE            │
                    │                                   │
                    │ Site A      Site B      Site C    │
                    │ Agent A     Agent B     Agent C   │
                    └───────────────────────────────────┘
```

---

# 43. Ключевой operational invariant

Самое важное архитектурное правило Control Plane:

[
\boxed{
Control\ Plane\ может\ наблюдать\ и\ менять\ policy,
но\ не\ должен\ быть\ необходим\ для\ обычной\ выдачи\ сайта
}
]

Например, нельзя строить:

```text
GET article
   ↓
dashboard API
   ↓
policy database
   ↓
serve article
```

Для обычного публичного HTML.

Вместо этого:

```text
versioned policy
     ↓
compiled edge configuration
     ↓
local serving
```

Control Plane публикует новую конфигурацию, но Caddy/edge способен продолжить работу с last-known-good configuration при полной недоступности Control Plane.

---

# 44. Что в итоге даёт центральный Control Plane

Без него платформа представляла бы собой:

```text
3 сайта
+
разрозненные логи
+
Observer
+
отдельные эксперименты
```

С ним она становится единой лабораторией:

[
\boxed{
Sites
+
Crawler\ Intelligence
+
Experimentation
+
Operations
+
C4C
}
]

Оператор из одной точки видит:

```text
что происходит
кто приходит
куда приходит
что изменилось
какие эксперименты работают
насколько достоверны данные
не вмешалась ли защита
в каком состоянии инфраструктура
сколько потенциального C4C-трафика существует
сколько полезной работы реально получено
```

Таким образом `dash.c4c-lab.tld` становится не просто графическим dashboard, а **центральной операторской системой всей Compute-for-Content Lab — Control Plane, объединяющим наблюдение, аудит, эксперименты и безопасное управление тремя независимыми content case studies.**
