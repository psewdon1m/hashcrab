const {fs,path,assert}=require('./common.cjs');
const {independentReview}=require('./independent-review.cjs');
const dir=process.argv[2]||'content/editorial';
const records=JSON.parse(fs.readFileSync(path.join(dir,'records.json')));
const sources=JSON.parse(fs.readFileSync(path.join(dir,'sources.json')));
function reject(name,id,change){
  const article=structuredClone(records.find(x=>x.id===id));
  const input=structuredClone(sources);
  assert(article);
  change(article,input);
  assert.throws(()=>independentReview([article],input),new RegExp(article.id),name);
  console.log('PASS '+name);
}
function find(input,id){return input.find(s=>s.sourceId===id).facts;}
reject('conditional BCD', 'site-a-modal-inert', (a,s)=>{
  find(s,'mdn-bcd')[a.claims[0].inputs[0].locator].support.chrome.partial_implementation=true;
});
reject('output cap exceeded','site-b-transcript-appendix',(a)=>{
  a.sections[0].table.rows[0][5]='fits';
});
reject('pricing unit lost','site-b-ticket-tags',(_,s)=>{
  delete find(s,'claude-pricing')['claude-haiku-4-5-20251001'].rateUnitTokens;
});
reject('unknown feature combination','site-b-cited-evidence',(a)=>{
  a.sections[0].table.rows[0][1]='Meets condition';
});
reject('swapped station','site-c-anchorage-04-temperature',(_,s)=>{
  find(s,'noaa-usw00026451')['DATE=04'].station='USW00026411';
});
reject('swapped month','site-c-anchorage-04-temperature',(_,s)=>{
  find(s,'noaa-usw00026451')['DATE=04'].month='05';
});
reject('missing replaced with zero','site-c-anchorage-04-temperature',(_,s)=>{
  const observation=find(s,'noaa-usw00026451')['DATE=04'];
  observation.rain.value='';
});
reject('wrong climate unit','site-c-anchorage-04-temperature',(_,s)=>{
  find(s,'noaa-usw00026451')['DATE=04'].rain.unit='mm';
});
function changeAnswer(record,answer){
  record.answer=answer;
  record.claims.find(c=>c.anchor==='answer').text=answer;
}
reject('wrong answer with correct price table','site-b-ticket-tags',a=>{
  assert.equal(a.sections[0].table.rows[0].at(-1),'12.00');
  changeAnswer(a,a.answer.replace('$12.00','$999.00'));
});
reject('wrong feasibility answer with correct capacity table','site-b-transcript-appendix',a=>{
  assert.equal(a.sections[0].table.rows[0][5],'exceeds');
  changeAnswer(a,'Haiku 4.5 fits a 70000-token response for this request.');
});
reject('false streaming answer with correct file-only table','site-b-queued-stream',a=>{
  assert.equal(a.sections[0].table.rows[0][2],'Accepted as file only; no partial output');
  changeAnswer(a,'Turning streaming off provides partial user-visible output.');
});
reject('changed scope despite equal table','site-c-anchorage-04-temperature',a=>{
  a.limitations='The station normal predicts the daily conditions of the entire city.';
  a.claims.find(c=>c.anchor==='limitations').text=a.limitations;
});
reject('wrong alternative dependency at an equal version maximum','site-a-unique-tags',a=>{
  const rows=a.sections.find(s=>s.id==='dependencies').table.rows;
  rows[1][1]=rows[1][1].replace('javascript.builtins.Array.from, ','');
  // Set.union and the other dependencies keep these rendered maxima unchanged.
  assert(a.sections[0].table.rows.every(row=>row[1]===row[3]));
});
reject('wrong tied limiting name at a fixed maximum','site-a-dialog-result',a=>{
  const row=a.sections[0].table.rows[0];
  assert.equal(row[1],row[3]);
  assert.equal(row[2].split(', ').length,3);
  row[2]=row[2].replace('HTMLDialogElement.returnValue','HTMLDialogElement.cancel_event');
});
const at=id=>records.find(r=>r.id===id);
for(const [id,versions] of [['flatten-rows',['69','62','12','12']],['slice-at-end',['92','90','15.4','15.4']]]){
  const record=at('site-a-'+id);
  independentReview([record],sources);
  assert.deepEqual(record.sections[0].table.rows.map(row=>row[3]),versions);
}
assert(at('site-b-caption-redrafts').sections[1].text.includes('$0.00035 for triage'));
const cache=at('site-b-cache-price-controls');
assert(cache.answer.includes('$0.000645 batch cache read')&&cache.answer.includes('$0.000215 batch cache read'));
assert(at('site-b-queued-stream').answer.includes('cannot stream partial output'));
independentReview([at('site-b-caption-redrafts'),cache,at('site-b-queued-stream')],sources);
console.log('PASS original browser floors, exact fractional USD and file-only delivery');
