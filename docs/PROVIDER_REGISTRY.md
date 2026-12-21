# Provider registry

## Snapshot contract

`registry-update` загружает каждый источник по HTTPS с timeout, redirect-host guard и
лимитом 4 MiB. Каждое тело получает SHA-256, CIDR проходят `net.ParseCIDR`, а общий
source-set hash определяет immutable version:

```text
registry.v1-<12 hex source-set hash>
```

Без `--activate` новая версия остаётся `CANDIDATE`. При активации предыдущая версия
становится `INACTIVE`, но её sources/ranges/classification events не изменяются.
Observation window сохраняет конкретную registry version; автоматическое обновление
не может незаметно поменять baseline analysis.

## Production sources

Production template включает:

- Googlebot — `https://developers.google.com/crawling/ipranges/common-crawlers.json`;
- OpenAI OAI-SearchBot — `https://openai.com/searchbot.json`;
- OpenAI GPTBot — `https://openai.com/gptbot.json`;
- OpenAI ChatGPT-User — `https://openai.com/chatgpt-user.json`;
- PerplexityBot — `https://www.perplexity.ai/perplexitybot.json`;
- Perplexity-User — `https://www.perplexity.ai/perplexity-user.json`.

Google описывает CIDR и forward-confirmed reverse DNS в
[официальном verification guide](https://developers.google.com/crawling/docs/crawlers-fetchers/verify-google-requests).
Perplexity требует использовать актуальные опубликованные ranges в
[crawler documentation](https://docs.perplexity.ai/docs/resources/perplexity-crawlers).
OpenAI feeds используются независимо для search, training и user-triggered agents.

Microsoft Bing проверяется по официальному forward-confirmed reverse DNS suffix
`.search.msn.com`, как предписывает
[Bing Webmaster documentation](https://www.bing.com/webmasters/help/how-to-verify-bingbot-3905dc26).
Положительный DNS result кэшируется на 24 часа, отрицательный — на 1 час, только по
HMAC endpoint fingerprint; exact IP в cache не сохраняется.

Common Crawl и Anthropic находятся в agent catalog, но остаются `CLAIMED_ONLY`, пока
не добавлен проверяемый официальный источник. Они не входят в verified experimental
metrics.

## Day-0 procedure

1. Выполнить `registry-update --activate` до создания observation window.
2. Сохранить source hashes и active version в acceptance evidence.
3. Убедиться, что `observation_windows.registry_version` равна активной версии.
4. Во время baseline загружать обновления только как candidate.
5. Новую active version применять в новом window либо через зарегистрированный
   protocol deviation; старые classification events не переписывать.

## Назначение агента в версии реестра

`registry_agents` фиксирует провайдера, имя агента, назначение, шаблон идентификации и правила DNS для каждой новой версии. Хеш набора официальных источников включает и определения из конфигурации. Применение новой версии может обновить текущий список агентов. Историческая аналитика читает назначение из версии, закреплённой в окне.

В отчёте отдельно показываются `ai_search`, `user_triggered_fetch`, `ai_training`, `classic_search` и `public_archive`. Если версия назначения отсутствует, выводится `unknown`. Заявленное имя может использоваться для фильтра трафика с пометкой `CLAIMED_ONLY`. Экспериментальные показатели используют только подтверждённые решения. `internal_test` исключён из эксперимента.
