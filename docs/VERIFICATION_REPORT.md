# Verification report

Дата локальной верификации: 2026-08-19. Toolchain: Go 1.27.0. Целевая платформа:
Linux amd64; дополнительный локальный прогон выполнен на Windows amd64.

## Выполнено

| Проверка | Результат |
|---|---|
| `go test ./...` | PASS, все Go packages |
| `go vet ./...` | PASS |
| Linux `go test -race -count=1 ./...` | PASS в `golang:1.27-bookworm` |
| JSON Schema parse | PASS, 5 schemas |
| ShellCheck | PASS, bootstrap/install/preflight/Nginx test scripts |
| Nginx 1.28 `nginx -t` | PASS с generated 243-page maps и dummy SAN test certificate |
| Official registry live test | PASS, Google/OpenAI/Perplexity feeds загрузились и дали >100 validated CIDR |
| CLI `prepare` + offline preflight | PASS: 3 sites, 243 pages, 216 articles, 72/72/72, 675 artifacts, 240 linked non-root pages |
| Production-config generate + preflight | PASS с release-layout и production registry definitions |
| Nginx-native event e2e | PASS: `+00:00` timestamp и `$request_time` → normalized milliseconds |
| Internal traffic exclusion | PASS: internal event классифицирован `INTERNAL`, latest provider-page unit содержит только external event |
| Aggregation repeat | PASS: тот же fact+classification watermark вернул тот же run ID |
| Backup → verify → clean restore | PASS: digests, counts, schema и SQLite integrity совпали |
| Configured backup bound | PASS: oversized ZIP не публикуется, временный файл удаляется |
| Operational alert recovery | PASS: reconciliation/dead-letter/lag/backup checks открывают и закрывают stable alerts |
| Frozen report snapshot | PASS: versioned payload и `INSUFFICIENT_DATA` на малой выборке |

## Million-event reconciliation

Запуск: `hashcrab stress --events 1000000 --chunk 10000`.

```text
core events                 1,000,000
expected inserted           1,000,003 (core + lock recovery + 2 copytruncate)
replay duplicates           100
dead letters                101 (100 corrupted + 1 request-ID collision)
collisions                  1
physical file generations   104
reconciliation mismatches   0
SQLite lock cursor          preserved
copytruncate generation     2
SQLite integrity            ok
elapsed                     258.078 s
temporary SQLite bytes      1,005,039,616
```

Первый Linux race-run обнаружил inode reuse при одинаковой terminal строке rotation.
После исправления identity использует device/inode/generation, stable prefix hash,
last committed line hash и full EOF hash. Linux stress/race повторён успешно.

## Environment gates до Day 0

Следующие пункты нельзя закрыть внутри репозитория и они остаются `FAIL/PENDING` до
проверки [семи поддоменов](VPS_INFRASTRUCTURE.md) на целевом VPS.

- реальные DNS, ACME/TLS и live monitor;
- Search Console/Bing ownership и sitemap submission;
- editorial review контролируемого корпуса;
- 24-hour production-like soak и 90-day storage projection;
- backup restore на фактическом VPS filesystem;
- фиксация Day-0 timestamps и подписание acceptance checklist оператором.

Ни один из этих gates не следует автоматически считать выполненным по результатам
локальных тестов.
