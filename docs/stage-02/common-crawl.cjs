// Node.js 22+ and curl. Reads the public indexes only, never the target sites.
// Optional local cache layout: <root>/CC-MAIN-2026-43/{cluster.idx,blkNNN.gz}.
const { execFileSync } = require('node:child_process')
const { createHash } = require('node:crypto')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const { gunzipSync } = require('node:zlib')
const assert = require('node:assert/strict')

const archives = [
  ['CC-MAIN-2026-43', '5be2d43599aa978d252433007bf7843aae4d241584500e7d1cd1ccff71fe33fb'],
  ['CC-MAIN-2026-47', 'da44edc02f8e026a6f3a23839ab4588f97355b1eea414e3324fb6854f4219b63']
]
const sections = {
  'A Can I use': 'com,caniuse)/',
  'A MDN Web': 'org,mozilla,developer)/en-us/docs/web/',
  'B World Time Buddy': 'com,worldtimebuddy)/',
  'B Savvy Time converter': 'com,savvytime)/converter/',
  'B Timeanddate meeting': 'com,timeanddate)/worldclock/meeting',
  'C WeatherSpark month': 'com,weatherspark)/m/',
  'C WeatherSpark year': 'com,weatherspark)/y/',
  'C WeatherSpark compare': 'com,weatherspark)/compare/',
  'C Climechart comparison': 'com,climechart)/en/climate-compare/',
  'D DocsBot comparison': 'ai,docsbot)/models/compare/',
  'D Artificial Analysis models': 'ai,artificialanalysis)/models/'
}

function read(archive, file, row) {
  const range = []
  if (row) {
    const [, , offset, size] = row
    range.push('--range', offset + '-' + (Number(offset) + Number(size) - 1))
  }
  if (process.argv[2]) {
    return readFileSync(join(process.argv[2], archive, row ? 'blk' + row[4] + '.gz' : file))
  }
  const url = 'https://data.commoncrawl.org/cc-index/collections/' + archive + '/indexes/' + file
  return execFileSync(process.platform === 'win32' ? 'curl.exe' : 'curl',
    ['-fsSL', '--retry', '2', '--max-time', '180', ...range, url],
    { maxBuffer: row ? Number(row[3]) + 65536 : 200 * 1024 * 1024 })
}

function collect([archive, sha256]) {
  const index = read(archive, 'cluster.idx')
  assert.equal(createHash('sha256').update(index).digest('hex'), sha256)
  const blocks = index.toString().trim().split('\n').map(line => line.trimEnd().split('\t'))
  const result = {}
  for (const [name, prefix] of Object.entries(sections)) {
    const paths = result[name] = new Set()
    // Include the preceding block, which can contain the beginning of the prefix.
    const first = blocks.findIndex(row => row[0] >= prefix)
    assert.ok(first > 0)
    for (let i = first - 1; i < blocks.length && (i < first || blocks[i][0].startsWith(prefix)); i++) {
      const row = blocks[i]
      const buf = read(archive, row[1], row)
      assert.equal(buf.length, Number(row[3]))
      const block = gunzipSync(buf).toString()
      assert.ok(block.startsWith(row[0] + ' '))
      for (const line of block.split('\n')) {
        if (!line.startsWith(prefix)) continue
        const { status, mime, url } = JSON.parse(line.slice(line.indexOf('{')))
        if (status === '200' && mime === 'text/html') paths.add(new URL(url).pathname)
      }
    }
  }
  result['C compare multiple IDs'] = new Set([...result['C WeatherSpark compare']]
    .filter(path => /\/\d+~\d+/.test(path)))
  result['D model comparisons'] = new Set([...result['D Artificial Analysis models']]
    .filter(path => path.startsWith('/models/comparisons/')))
  return result
}

const [oct, nov] = archives.map(collect)
console.table(Object.keys(oct).map(section => ({
  section, october: oct[section].size, november: nov[section].size,
  both: [...oct[section]].filter(path => nov[section].has(path)).length
})))
