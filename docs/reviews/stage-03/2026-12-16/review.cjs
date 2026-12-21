// Run at the repository root. The two negative tests only change disposable copies.
// This reproduces the 16 December review of editorial-content.v1, not a release gate.
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const {spawnSync} = require('node:child_process');
const read = name => JSON.parse(fs.readFileSync(name, 'utf8'));
const records = read('content/editorial/records.json');
const sources = read('content/editorial/sources.json');
const mdn = sources.find(s => s.sourceId === 'mdn-bcd');
const quality = read('docs/stage-03/evidence/quality.json');

function grams(text, width) {
  const words = text.toLowerCase().match(/[\p{L}\p{N}]+/gu) || [];
  const n = Math.min(width, words.length);
  const result = new Set();
  for (let i=0; n && i+n<=words.length; i++) result.add(words.slice(i,i+n).join(' '));
  return result;
}
function similarity(a,b) {
  let shared = 0;
  for (const token of a) if (b.has(token)) shared++;
  return shared / (a.size + b.size - shared || 1);
}
function fingerprint(record) {
  const text=[record.answer, record.limitations], cells=[];
  for (const s of record.sections) {
    text.push(s.title, s.text);
    if (s.table) {
      text.push(s.table.caption);
      cells.push(...s.table.columns, ...s.table.rows.flat());
    }
  }
  const plain=text.concat(cells).join(' ').toLowerCase();
  let masked=plain.replace(/us[wc][a-z0-9]+|claude-[a-z0-9-]+|[0-9]+(?:[.,][0-9]+)*/ig,' number ');
  for (const claim of record.claims) for (const ref of claim.inputs)
    if (ref.sourceId===mdn.sourceId) masked=masked.replaceAll(ref.locator.toLowerCase(),' feature ');
  return [grams(plain,5), grams(masked,5), grams(record.question,3), grams(cells.join(' '),3)];
}
const sets=records.map(fingerprint);
const thresholdPairs=[];
let comparisons=0;
for (let i=0; i<records.length; i++) for (let j=i+1; j<records.length; j++) {
  comparisons++;
  const scores=sets[i].map((set,k)=>similarity(set,sets[j][k]));
  if (Math.max(...scores)>=0.75) {
    const [text,masked,question,table]=scores;
    thresholdPairs.push({first:records[i].id, second:records[j].id, text,masked,question,table});
  }
}
const deep=read('docs/stage-03/deep-review.json').blocks.filter(x=>x.id.startsWith('site-b'));
const report={comparisons, declaredFlagged:quality.similarity.flagged?.length||0, thresholdPairs,
  modelDeepReviews:deep.length, modelFragmentSets:[...new Set(deep.map(x=>x.fragments.map(f=>f.sourceId).join('/')))]};
const browsers=['chrome','firefox','safari','safari_ios'];
report.browserExamples=[['flatten-rows',['flatMap','includes']], ['slice-at-end',['at','slice']]].map(([slug,retained])=>{
  const record=records.find(r=>r.id==='site-a-'+slug);
  const floors=browsers.map(b=>retained.map(f=>mdn.facts['javascript.builtins.Array.'+f].support[b].version_added)
    .sort((a,b)=>String(a).localeCompare(String(b),'en',{numeric:true})).at(-1));
  return {id:record.id, fallback:record.sections.find(s=>s.id==='fallback').text, retained, floors,
    listed:record.sections.find(s=>s.table).table.rows.map(row=>row[3])};
});
const binary=process.argv[2] && path.resolve(process.argv[2]);
if (binary && !fs.existsSync(binary)) throw Error('Missing executable');
const tmp=fs.mkdtempSync(path.join(os.tmpdir(),'hashcrab-review-03-'));
try {
  for (const dir of ['config','content/editorial','content/scripts','content/templates'])
    fs.cpSync(dir,path.join(tmp,dir),{recursive:true});
  const file=p=>path.join(tmp,p);
  function run(exe,...args) {
    const op=spawnSync(exe,args,{cwd:tmp,encoding:'utf8',maxBuffer:16*1024*1024});
    if (op.error) throw op.error;
    return {exit:op.status,...(op.status===0?{}:{detail:op.stderr.trim().slice(0,320)})};
  }
  const prepare=mode=>run(process.execPath,'content/scripts/prepare.cjs',mode,'content/editorial','content/editorial');
  const check=name=>run(binary,'content-check','--config','config/lab.editorial.yaml','--report',name+'.json');
  report.control={verify:prepare('verify'),...(binary?{check:check('base')}:{})};
  if (report.control.verify.exit!==0 || report.control.check?.exit) throw Error(JSON.stringify(report.control));
  const model=file('content/scripts/models.cjs'), original=fs.readFileSync(model,'utf8');
  const marker="result.push(article({site:'site-b'";
  const mutated=original.replace(marker,()=> "if (slug==='ticket-tags') answer=answer.replace('$12.00','$999.00');\n    "+marker);
  if (mutated===original) throw Error('Generator changed. Adapt the test to the new generator.');
  fs.writeFileSync(model,mutated);
  const full=prepare('full');
  report.wrongAnswer={full};
  if (full.exit===0) {
    const record=read(file('content/editorial/records.json')).find(a=>a.id==='site-b-ticket-tags');
    Object.assign(report.wrongAnswer,{answer:record.answer, tableTotal:record.sections[0].table.rows[0].at(-1),
      status:record.review.status, verify:prepare('verify'), ...(binary?{check:check('answer')}:{})});
  }
  fs.writeFileSync(model,original);
  const input='content/editorial/records.json';
  fs.copyFileSync(input,file(input));
  const {canonical,hash,write}=require(file('content/scripts/common.cjs'));
  const pricing=sources.find(s=>s.sourceId==='claude-pricing');
  const rate=pricing.facts['claude-haiku-4-5-20251001'];
  const previous=rate.input;
  rate.input=previous*2;
  pricing.factsHash=hash(canonical(pricing.facts));
  write(file('content/editorial'),'sources.json',sources);
  report.changedSource={previous, changed:rate.input, verify:prepare('verify'), ...(binary?{
    check:check('rate'), generate:run(binary,'generate','--config','config/lab.editorial.yaml','--out','gen-rate')}:{})};
  console.log(JSON.stringify(report,null,2));
} finally {
  fs.rmSync(tmp,{recursive:true,force:true});
}
