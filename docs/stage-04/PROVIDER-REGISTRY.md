# Реестр краулеров для SEO/GEO twins

Проверка первоисточников — 17 декабря 2026. Начальная версия конфигурации — `twins-registry.v1`. Локальный стенд использует тестовые сети с явной привязкой к ролям. Поставщики проверялись по официальным источникам документации, рабочие снимки CIDR из стенда не запрашивались.

| Поставщик и агент | Назначение | Проверка | Источник и доступность |
| --- | --- | --- | --- |
| OpenAI · OAI-SearchBot | AI-поиск | Отдельный CIDR и однозначный UA | Опубликован официальный список. [OpenAI Crawlers](https://developers.openai.com/api/docs/bots), [сети SearchBot](https://openai.com/searchbot.json) |
| OpenAI · GPTBot | Обучение | Отдельный CIDR и однозначный UA | Опубликован официальный список. [Сети GPTBot](https://openai.com/gptbot.json) |
| OpenAI · ChatGPT-User | Пользовательская выдача | Отдельный CIDR и однозначный UA | Опубликован официальный список. [Сети ChatGPT-User](https://openai.com/chatgpt-user.json) |
| Anthropic · Claude-SearchBot, ClaudeBot, Claude-User | AI-поиск, обучение, пользовательская выдача | Общий CIDR подтверждает поставщика. Для назначения нужен один однозначный UA. | Доступен опубликованный список провайдера. [Назначения](https://support.claude.com/en/articles/8896518-does-anthropic-crawl-data-from-the-web-and-how-can-site-owners-block-the-crawler), [общие сети](https://claude.com/crawling/bots.json) |
| Perplexity · PerplexityBot, Perplexity-User | AI-поиск, пользовательская выдача | Два списка CIDR и однозначный UA | Оба списка указаны поставщиком. [Perplexity Crawlers](https://docs.perplexity.ai/docs/resources/perplexity-crawlers) |
| Google · Googlebot | Классический поиск | Сети обычных краулеров или обратный DNS с прямой проверкой | Оба способа описаны в справке. [Google verification](https://developers.google.com/crawling/docs/crawlers-fetchers/verify-google-requests) |
| Microsoft · bingbot | Классический поиск | Обратный DNS `.search.msn.com` с прямой проверкой | Справка Bing требует JS. Доступность рабочего DNS проверяется на закрытом предстартовом стенде. [Bing verification](https://www.bing.com/webmasters/help/how-to-verify-bingbot-3905dc26) |
| Common Crawl · CCBot | Публичный архив | Выделенные CIDR и однозначный UA | Опубликованы сети IPv4 и IPv6. [CCBot](https://commoncrawl.org/ccbot), [сети](https://index.commoncrawl.org/ccbot.json) |

В основную формулу допускается подтверждённый `ai_search`. События с подтверждённым поставщиком и неоднозначной ролью получают отдельную категорию. Обновление реестра хранит SHA-256 источника и UTC загрузки. Локальное планирование допускает конфигурационный снимок. Перед live требуется активированный сетевой снимок, проверка полноты источников и свежести. Новые загрузки в ходе наблюдения оформляются как кандидаты. [Порядок запуска](RUNBOOK.md).

