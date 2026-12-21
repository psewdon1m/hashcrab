// Вход ТЗ. Читает локальную сборку после preflight и формирует план без публикации.
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const sha = value => createHash('sha256').update(value).digest('hex');
const readJSON = file => JSON.parse(fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, ''));
const dir = process.argv[2];
assert(dir, 'node twin-plan.cjs RELEASE_DIRECTORY [NEW_PLAN.json]');
const m = readJSON(path.join(dir, 'corpus-manifest.json'));
assert.equal(m.manifestHash, 'fe24e691cca0f7cd4c84a71f7c144bdfddd7f0e29ca838e323bc0afea974cc8b');
const original = m.sites.find(s => s.id === 'site-c');
assert.equal(original.publicHostname, 'climate.hashcrab.example');
const inputs = readJSON(path.join(__dirname,'../../content/editorial/records.json')).filter(a => a.siteId === original.id);
const records = new Map(inputs.map(a => [a.id, a]));
assert.equal(inputs.length,72);
assert.equal(records.size,72);
const pages = m.pages.filter(p => p.siteId === original.id).sort((a,b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
assert.equal(pages.length,81);
const seed = 'hashcrab-seo-geo-pilot-2026-12-17-v1';
const hosts = ['climate-a','climate-b'];
if (parseInt(sha(seed + '\nhost').slice(0,2),16) & 1) hosts.reverse();
const variants = {
  v0: {siteId:'site-d', label:hosts[0], package:'minimal'},
  v1: {siteId:'site-c', label:hosts[1], package:'full'}
};
const paths = new Set(), ids = new Set(), hubs = new Map(), claims = new Set();
const pairs = [], support = [];
for (const page of pages) {
  const route = page.canonicalPath;
  assert(/^\/(?:[a-z0-9-]+\/)*$/.test(route) && !paths.has(route));
  paths.add(route);
  assert(page.id.startsWith('site-c-'));
  const row = {sourceId:page.id, pageType:page.pageType, path:route,
    v0PageId:page.id.replace(/^site-c-/,'site-d-'), v1PageId:page.id};
  for (const id of [row.v0PageId,row.v1PageId]) {
    assert(!ids.has(id));
    ids.add(id);
  }
  const html = fs.readFileSync(path.join(dir,'hosts',original.publicHostname,route,'index.html'));
  assert.equal(sha(html),page.canonicalHash,page.id);
  if (page.pageType !== 'article') {
    support.push(row);
    continue;
  }
  const a = records.get(page.id);
  assert(a && a.title === page.title && a.hubId === page.hubId && a.path === route);
  for (const c of a.claims) {
    assert(c.id && !claims.has(c.id));
    claims.add(c.id);
  }
  hubs.set(a.hubId,1+(hubs.get(a.hubId)||0));
  const body=html.toString('utf8').match(/<article class="article-body">[\s\S]*?<\/article>/g);
  assert.equal(body?.length,1);
  pairs.push({...row, pairId:'climate-'+page.id.slice(7), hubId:a.hubId, tier:page.complexityTier,
    revision:a.revision, recordSha256:sha(JSON.stringify(a)), localArticleSha256:sha(body[0]), passages:a.claims.length});
}
assert.equal(hubs.size,4);
for (const n of hubs.values()) assert.equal(n,18);
assert.equal(pairs.length,72);
assert.equal(support.length,9);
assert.equal(claims.size,270);
assert.equal(ids.size,162);
const plan = {schema:'seo-geo-twins.plan.v1', status:'REFERENCE_ONLY', seed, sourceManifestHash:m.manifestHash,
  fixturePublishedAt:m.plannedPublishedAt, variants, pairs, support};
const result=JSON.stringify(plan,null,2)+'\n';
if (process.argv[3]) fs.writeFileSync(process.argv[3],result,{flag:'wx'});
else process.stdout.write(result);
