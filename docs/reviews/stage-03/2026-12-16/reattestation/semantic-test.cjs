// Run from the repository root with a freshly built hashcrab executable.
// Each test uses a private copy. No submitted article or source file is modified.
'use strict';
const fs=require('node:fs');
const path=require('node:path');
const os=require('node:os');
const assert=require('node:assert/strict');
const {spawnSync}=require('node:child_process');
const bin=path.resolve(process.argv[2]);
const scratch=fs.mkdtempSync(path.join(os.tmpdir(),'hashcrab-semantic-test-'));
const results=[];
const cases=[
  ['control','ticket-tags'],
  ['price','ticket-tags',"' costs $'+cost","' costs $'+(cost==='12.00'?'999.00':cost)"],
  ['capacity','transcript-appendix','models.filter((_,j)=>valid[j][i])','models.filter((_,j)=>valid[j][1-i])'],
  ['stream','queued-stream','Message Batches cannot stream partial output on either','Message Batches can stream partial output on both']
];
function run(cwd,exe,...args){
  const p=spawnSync(exe,args,{cwd,encoding:'utf8',maxBuffer:16*1024*1024});
  if(p.error)throw p.error;
  assert.notEqual(p.status,null);
  return {exit:p.status,...(p.status?{reason:(p.stderr.split(/\r?\n/).find(line=>line.startsWith('Error:')||line.includes('ERROR '))||p.stderr).slice(0,220)}:{})};
}
try {
  for (const [type,slug,from,to] of cases) {
    const dir=path.join(scratch,type);
    for(const p of ['config','content/editorial','content/templates','content/scripts'])fs.cpSync(p,path.join(dir,p),{recursive:true});
    const copy=path.join(dir,'content/scripts/model-copy.cjs');
    const script=fs.readFileSync(copy,'utf8');
    if(from){
      assert(script.includes(from),'Update the test for the current version of model-copy.cjs');
      fs.writeFileSync(copy,script.replace(from,()=>to));
    }
    const prepare=m=>run(dir,process.execPath,'content/scripts/prepare.cjs',m,'content/editorial','content/editorial');
    const row={type,id:'site-b-'+slug,full:prepare('full')};
    results.push(row);
    if(row.full.exit!==0)continue;
    const article=JSON.parse(fs.readFileSync(path.join(dir,'content/editorial/records.json'))).find(x=>x.id===row.id);
    Object.assign(row,{answer:article.answer,table:article.sections[0].table.rows[0],status:article.review.status,
      verify:prepare('verify'),quality:run(dir,bin,'content-check','--config','config/lab.editorial.yaml','--report','quality.json'),
      generate:run(dir,bin,'generate','--config','config/lab.editorial.yaml','--out','generated')});
    if (row.generate.exit===0){
      const html=fs.readFileSync(path.join(dir,'generated/hosts/content-b.example/articles',row.id,'index.html'),'utf8');
      row.inHTML=html.includes(article.answer);
    }
  }
  console.log(JSON.stringify(results,null,2));
  const [valid,...bad]=results;
  if (!valid.inHTML || valid.verify.exit || valid.quality.exit || bad.some(x=>!x.full.exit)) process.exitCode=1;
} finally {
  fs.rmSync(scratch,{recursive:true,force:true});
}
