# ADR-0004: Control Plane вне data-plane critical path

**Статус:** принято

## Решение

Public requests обслуживаются локальными статическими artifacts и last-known-good Nginx configuration. Dashboard/API/SQLite не участвуют в отдаче canonical content.

## Последствия

Baseline Control Plane read-only. Изменения конфигурации проходят repository validation и deployment.

