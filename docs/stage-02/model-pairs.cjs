// Exploratory screen on a local snapshot of https://models.dev/api.json.
// Uses nominal text rates only. Does not call models or validate live offers.
const { readFileSync } = require('node:fs')
const { createHash } = require('node:crypto')
const raw = readFileSync(process.argv[2] || 'models.json')
const catalog = JSON.parse(raw)
console.log('sha256', createHash('sha256').update(raw).digest('hex'))

const providers = ['openai', 'anthropic', 'google', 'mistral', 'deepseek', 'xai']
const summary = { records: 0, profiles: 0, pairs: 0, tradeoffs: 0, reversals: 0 }
const examples = []
const workloads = [[32000, 1000], [1000, 8000]]

for (const provider of providers) {
  const groups = new Map()
  for (const m of Object.values(catalog[provider].models)) {
    if (m.status || !m.modalities?.input?.includes('text') || !m.modalities?.output?.includes('text')) continue
    const fields = [m.cost?.input, m.cost?.output, m.limit?.context, m.limit?.output]
    if (!fields.every(v => Number.isFinite(v) && v > 0)) continue
    summary.records++
    const key = fields.join(',')
    if (!groups.has(key)) groups.set(key, { fields, ids: [] })
    groups.get(key).ids.push(m.id)
  }
  const profiles = [...groups.values()]
  summary.profiles += profiles.length
  console.log(provider, profiles.length)
  for (const [i, a] of profiles.entries()) {
    for (const b of profiles.slice(i + 1)) {
      summary.pairs++
      // Lower price and larger limits are preferable on these four dimensions.
      const delta = a.fields.map((v, j) => (v - b.fields[j]) * (j < 2 ? 1 : -1))
      if (Math.min(...delta) < 0 && Math.max(...delta) > 0) summary.tradeoffs++
      const differences = workloads.map(([input, output]) => input * delta[0] + output * delta[1])
      if (differences[0] * differences[1] < 0) {
        summary.reversals++
        examples.push({ provider, first: a.ids, second: b.ids })
      }
    }
  }
}
console.log(JSON.stringify({ summary, examples }, null, 2))
