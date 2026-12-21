# ADR-0005: immutable assignment и content snapshot

**Статус:** принято

## Решение

До Day 0 фиксируются assignment manifest и hashes фактически развёрнутых artifacts. После старта изменение создаёт новую experiment/snapshot version либо protocol deviation.

## Последствия

Generator обязан быть детерминирован, а preflight сравнивает local manifest, deployed artifacts и database records.

