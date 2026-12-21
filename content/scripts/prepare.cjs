const {fs,path,assert,canonical,hash,write} = require('./common.cjs');
const {modelFacts,modelArticles}=require('./models.cjs');
const {stationFacts,climate}=require('./climate.cjs');
const {web,articles:webArticles}=require('./web.cjs');
const {independentReview,reviewAndSeal,verifySeals}=require('./independent-review.cjs');
const {performance}=require('node:perf_hooks');

const [mode,input,out]=process.argv.slice(2);
if (!['freeze-source','pilot','full','verify'].includes(mode)||!input||!out) {
  console.error('Usage: node content/scripts/prepare.cjs freeze-source|pilot|full|verify INPUT OUTPUT');
  process.exit(2);
}
const start=performance.now();
function receipts(records,proof){
  return {schema:'hashcrab-review-receipts.v3',reviews:records.map((record,i)=>({
    id:record.id,contentHash:proof[i].contentHash,inputHash:proof[i].inputHash,method:proof[i].method,
    answer:record.answer,limitations:record.limitations
  }))};
}
if(mode==='freeze-source'){
  const sources=[...modelFacts(input),...web(input),...stationFacts(input)];
  write(out,'sources.json',sources);
  console.log(JSON.stringify({sources:sources.length,elapsedMs:Math.round(performance.now()-start)}));
}else{
  const sources=JSON.parse(fs.readFileSync(path.join(input,'sources.json')));
  for(const source of sources) assert.equal(hash(canonical(source.facts)),source.factsHash,source.sourceId);
  const siteA=webArticles(sources.filter(s=>s.sourceId==='mdn-bcd'));
  const siteB=modelArticles(sources);
  const siteC=climate(sources.filter(s=>s.publisher.startsWith('NOAA')));
  const sites=[siteA,siteB,siteC];
  const articles=sites.flat();
  assert.equal(articles.length,216);
  assert.equal(new Set(articles.map(x=>x.id)).size,216);
  for(const site of sites){
    assert.equal(site.length,72);
    for(const hub of new Set(site.map(a=>a.hubId)))assert.equal(site.filter(a=>a.hubId===hub).length,18,hub);
  }
  const sourceByID=new Map(sources.map(s=>[s.sourceId,s]));
  for(const a of articles){
    for(const {inputs} of a.claims){
      for(const ref of inputs) assert(sourceByID.get(ref.sourceId)?.facts[ref.locator]!==undefined,a.id+' '+ref.locator);
    }
  }
  const plan=articles.map(a=>({
    id:a.id,siteId:a.siteId,hubId:a.hubId,question:a.question,objectOrPeriod:a.title,
    sources:a.claims[0].inputs,expectedResult:a.answer,
    editorialDistinction:a.sections.at(-1).text
  }));
  const pilot=sites.flatMap(entries=>{
    const hubs=[...new Set(entries.map(x=>x.hubId))];
    const take=['site-b'].includes(entries[0].siteId)?[2,1,1,2]:[2,2,1,1];
    return hubs.flatMap((h,i)=>entries.filter(x=>x.hubId===h).slice(0,take[i]));
  });
  if(mode==='pilot'){
    assert.equal(pilot.length,18);
    assert.equal(new Set(pilot.map(a=>a.siteId+'/'+a.hubId)).size,12);
    const approved=reviewAndSeal(pilot,sources);
    write(out,'plan.json',plan);
    write(out,'pilot.json',approved.review);
    write(out,'pilot-records.json',approved.records);
  }else if(mode==='full'){
    const approved=reviewAndSeal(articles,sources);
    write(out,'records.json',approved.records);
    write(out,'review-receipts.json',receipts(approved.records,approved.review));
  }else{
    const records=JSON.parse(fs.readFileSync(path.join(input,'records.json')));
    const proof=independentReview(records,sources);
    verifySeals(records,proof);
    assert.deepEqual(JSON.parse(fs.readFileSync(path.join(input,'review-receipts.json'))),receipts(records,proof),'Independent review receipts differ from the current verified articles');
    assert.deepEqual(reviewAndSeal(articles,sources).records,records,'The reviewed records differ from the current plans');
    write(out,'review.json',proof);
  }
  console.log(JSON.stringify({mode,planned:plan.length,records:mode==='pilot'?pilot.length:articles.length,
    networkCalls:0,llmCalls:0,elapsedMs:Math.round(performance.now()-start)}));
}
