# ADR-0003: append-only classification и позднее enrichment exposure

**Статус:** принято

## Решение

Edge не классифицирует crawler. Classifier создаёт immutable решение для конкретных classifier/registry versions. Exposure на edge не содержит provider/agent; identity присоединяется aggregation run.

## Последствия

Report всегда фиксирует версии. Новая registry version создаёт новый analysis snapshot, не меняя старый отчёт задним числом.

