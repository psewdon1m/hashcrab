# ADR-0002: чувствительный raw log и encrypted sidecar

**Статус:** принято

## Решение

Nginx пишет один root/group-protected `edge_raw_event.v1` с source IP. Ingestion создаёт логическое edge event без IP и AES-GCM encrypted private row.

## Причины

Два независимых edge log создают проблему атомарного join и разной ротации. Один транспортный log проще надёжно reconcile.

## Последствия

Raw JSONL считается private data, имеет строгие permissions и срок не более семи дней после confirmed ingestion. Обычный backup его не копирует.

