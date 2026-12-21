# ADR-0001: модульный Go-монолит, Nginx и SQLite

**Статус:** принято

## Решение

Использовать Nginx как production edge, один Go repository/binary с несколькими командами и SQLite WAL как baseline store.

## Причины

- static content не зависит от application runtime;
- Nginx предоставляет request ID, JSON logging и limits;
- Go даёт один малоресурсный deploy artifact;
- SQLite достаточен для одного VPS и контролируемого writer;
- единый код снижает стоимость согласования event versions.

## Последствия

Heavy analytics выполняются background jobs. При подтверждённой write contention допускается переход на PostgreSQL отдельным ADR, но не до измерений.

