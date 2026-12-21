# Applicability matrix

Матрица создана до изменения application code согласно `.docs/UNIFICATION_SPECIFICATION.md`.

| Документ / раздел | Статус | Применение и evidence |
|---|---|---|
| System Unification Specification | applicable | Определяет workflow, evidence и handoff |
| Part I ``1–5, 9 | applicable | Login, navigation, settings, theme, feedback, responsive/accessibility для Control Plane |
| Part I `6 | partially applicable | Sticky toolbar применяется к bounded collections; create/reorder отсутствуют в read-only baseline |
| Part I ``7–8 | not applicable | В baseline нет node canvas, document nodes или dependency graph |
| Part II ``10–12 | applicable | Operational/audit separation, redaction, bounded logs, paginated view и authorized ZIP export |
| Part III ``13–17 | applicable | Backup scope, manifest, digests, bounds, safe restore и round-trip test |
| Part IV ``18–23 | applicable | Host-native bootstrap/installer, env contract, health gates и bounded diagnostics |
| Part V ``24–27, 33 | applicable | CI, tag release artifacts, manifest/checksums и supply-chain boundaries |
| Part V ``28–32, 34 | not applicable | Privileged local updater, self-update и portable client исключены из baseline |
| Part VI | applicable | Неприменимые canvas/updater items маркируются evidence, остальные входят в verification matrix |
| SEO/GEO ``1–10, 17–23, 25–29 | applicable | SSR, canonical, JSON-LD, discovery, links, accessibility, performance, logs, CI |
| SEO/GEO `11 llms.txt | explicit exception | Не входит в baseline treatment; см. material divergence MD-001 |
| SEO/GEO ``12–13 | partially applicable | HTML, Markdown, JSON и Evidence формируются из одной принятой записи. PDF и генерация через LLM API не входят в выпуск |
| SEO/GEO `14 | partially applicable | Статический Evidence endpoint есть у Machine/Gateway; search/vector API отсутствует |
| SEO/GEO `15 | not applicable | Нет state-changing Agent API |
| SEO/GEO `16 | partially applicable | Search Console/Bing manual workflow; IndexNow/Google API не входят |
| SEO/GEO `24 | partially applicable | Действуют контроль первичных данных, редакционный пересчёт и проверка производных файлов. Локальная сборка обходится без ключей и сетевых вызовов |

## Deployable units

- Nginx data plane;
- `hashcrab` host-native binary с отдельными command/service modes;
- generated static site artifacts;
- SQLite data store;
- systemd units/timers.

## User-facing surfaces

- три public sites;
- agent discovery hosts;
- private Control Plane login/dashboard/API;
- operator CLI и runbooks.

## Authoritative state

- configuration and experiment definition;
- assignments and content snapshots;
- request/classification/exposure/safety events;
- registry versions;
- aggregation/report snapshots;
- audit and backup manifests.

## Update scope

CI release artifacts и ручной host-native upgrade входят. Автономный privileged updater, web-triggered update и self-update не входят.

