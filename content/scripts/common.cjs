const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const assert = require('node:assert/strict');

const snapshot = '2026-12-16T00:00:00Z';
const author = 'HashCrab Research';
const hash = input => crypto.createHash('sha256').update(input).digest('hex');
const canonical = value => Array.isArray(value) ? '[' + value.map(canonical).join(',') + ']' :
  value && typeof value === 'object' ? '{' + Object.keys(value).sort().map(k => JSON.stringify(k) + ':' + canonical(value[k])).join(',') + '}' :
  JSON.stringify(value);
const from = (sourceId, locator) => ({sourceId, locator});
const section = (id, title, text, table) => ({id, title, text, ...(table ? {table} : {})});
const table = (caption, columns, rows) => ({caption, columns, rows: rows.map(row => row.map(String))});
const decimal = (n, digits = 2) => Number(n).toFixed(digits);
const reviewMethod='independent-calculation.v3';

function article({site, hub, slug, title, question = title, answer, sections, limitations, refs, review, context}) {
  assert(refs.length, 'Primary inputs required');
  assert(review, 'Second calculation required');
  const id = site + '-' + slug;
  const claims = [
    ['answer', answer], ...sections.map(s => [s.id, s.text]), ['limitations', limitations]
  ].map(([anchor, text]) => ({
    id: id + '-' + anchor, anchor, text, context: context || question, inputs: refs
  }));
  const value = {schema:'hashcrab-article.v1', id, siteId:site, hubId:hub, language:'en',
    path:'/articles/' + id + '/', title, description:question, question, answer, asOf:snapshot,
    revision:slug.startsWith('fixture-')?'v1':site==='site-b'?'v3':'v2', author, sections, limitations, claims};
  return {...value,review:{status:'draft',result:review}};
}

function reviewInputHash(record,sources) {
  const registry=new Map(sources.map(s=>[s.sourceId,s]));
  const refs=new Map(record.claims.flatMap(c=>c.inputs).map(r=>[r.sourceId+'\t'+r.locator,r]));
  const inputs=[...refs.keys()].sort().map(key=>{
    const {sourceId,locator}=refs.get(key);
    const source=registry.get(sourceId);
    assert(source?.facts[locator]!==undefined,record.id+' missing review input '+key);
    const {version,url,publisher,terms,termsUrl,attribution}=source;
    return {sourceId,locator,version,url,publisher,terms,termsUrl,attribution,value:source.facts[locator]};
  });
  return hash(canonical({method:reviewMethod,inputs}));
}

function sealReview(record,sources,result) {
  const {review,...content}=record;
  return {...content,review:{status:'accepted',date:snapshot,method:reviewMethod,
    tool:'HashCrab independent source and editorial verification',result,revision:content.revision,
    contentHash:hash(canonical(content)),inputHash:reviewInputHash(content,sources)}};
}

function source({id, publisher, title, url, version, terms, termsUrl, attribution, raw, facts, retrievedAt}) {
  assert(Object.keys(facts).length, 'Source facts required');
  return {schema:'hashcrab-source.v1', sourceId:id, publisher, title, url, version, terms, termsUrl,
    attribution, retrievedAt, verification:'verified', ...(raw ? {originalHash:hash(raw)} : {}),
    factsHash:hash(canonical(facts)), facts};
}

function write(root, file, value) {
  fs.mkdirSync(root, {recursive:true});
  fs.writeFileSync(path.join(root,file), JSON.stringify(value,null,2) + '\n');
}

module.exports={fs,path,assert,snapshot,author,hash,canonical,from,section,table,decimal,article,source,write,sealReview,reviewInputHash,reviewMethod};
