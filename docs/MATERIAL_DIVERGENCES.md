# Material divergences

## MD-001: llms.txt исключён из baseline

**Applicable guide:** `.docs/SEO and GEO.md` `11 и Definition of Done.  
**Rule:** `llms.txt` генерируется из canonical registry и доступен как discovery surface.

**Product-specific implementation:** исходное ТЗ `10 определяет `llms.txt` как отдельный research mechanism, не входящий в Base/Machine/Gateway. Оператор дополнительно зафиксировал отсутствие factor experiments в baseline.

**Difference:** baseline intentionally не публикует `llms.txt`.

**Impact:**

- обычные HTML/sitemap/robots/RSS/internal links сохраняются;
- отсутствует один необязательный experimental discovery surface;
- cohorts не загрязняются глобальной feature;
- rollback прост: включить отдельный experiment flag и сгенерировать artifact из того же registry.

**Options considered:**

1. публиковать глобально и нарушить product experiment;
2. не публиковать в baseline;
3. рандомизировать сейчас и расширить baseline scope.

**Decision:** option 2. Решение явно содержится в product ТЗ и подтверждено оператором перед реализацией.

**Verification:** CI подтверждает отсутствие `llms.txt` при выключенном flag и корректную генерацию только в отдельном test fixture.

## Остальные расхождения

На момент baseline recording существующей реализации не было. Новые material divergences добавляются сюда до соответствующего изменения кода.

