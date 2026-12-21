const {fs,path,assert,write}=require('./common.cjs');

const [data,run,output]=process.argv.slice(2);
if(!data||!run||!output)throw Error('Usage: node content/scripts/deep-review.cjs CONTENT_DIR CHECK_DIR OUTPUT_DIR');
const quality=JSON.parse(fs.readFileSync(path.join(run,'quality.json')));
const manifest=JSON.parse(fs.readFileSync(path.join(run,'release-a','corpus-manifest.json')));
const checks=JSON.parse(fs.readFileSync(path.join(run,'review.json')));
const sources=JSON.parse(fs.readFileSync(path.join(data,'sources.json')));
const result=Object.entries(quality.deepReview).sort(([a],[b])=>a.localeCompare(b)).map(([block,id])=>{
  const rec=checks.find(r=>r.id===id);
  assert(rec,block+' '+id);
  const fragments=rec.inputs.map(ref=>{
    const source=sources.find(s=>s.sourceId===ref.sourceId);
    const fact=source?.facts[ref.locator];
    assert(fact!==undefined);
    return {...ref,url:source.url,fact};
  });
  return {block,id,fragments,review:rec.check,recomputed:rec.verified,contentHash:rec.contentHash,inputHash:rec.inputHash};
});
assert.equal(result.length,36);
write(output,'deep-review.json',{manifestHash:manifest.manifestHash,key:'hashcrab-stage03-deep-review-v1',blocks:result});
const affected=new Set(['site-a-flatten-rows','site-a-slice-at-end','site-a-unique-tags','site-a-intersection-permissions',
  'site-a-responsive-player','site-a-remember-choice','site-c-phoenix-08-rain-days','site-c-phoenix-08-shift',
  'site-c-albuquerque-08-temperature','site-c-albuquerque-07-shift','site-c-tucson-07-rain-days','site-c-tucson-06-shift',
  'site-b-ticket-tags','site-b-caption-redrafts','site-b-cache-price-controls','site-b-queued-stream']);
for(const check of checks)if(check.id.startsWith('site-b-'))affected.add(check.id);
const touched=new Set([...affected].map(id=>quality.complexity[id].block));
const blocks=[...touched].sort().map(block=>{
  const records=checks.filter(check=>quality.complexity[check.id].block===block);
  assert.equal(records.length,6,block+' expanded review');
  return {block,records:records.map(({id,inputHash,contentHash,verified})=>({id,inputHash,contentHash,verified}))};
});
const families=Object.fromEntries(['site-a','site-b','site-c'].map(site=>{
  const checked=checks.filter(check=>check.id.startsWith(site+'-')).map(({id,inputHash,contentHash})=>({id,inputHash,contentHash}));
  assert.equal(checked.length,72,site+' transform coverage');
  return [site,checked];
}));
write(output,'expanded-review.json',{manifestHash:manifest.manifestHash,affected:[...affected],blocks,families,similarityPairs:quality.similarity.pairs});
