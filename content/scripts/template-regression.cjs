const os=require('node:os');
const {spawnSync}=require('node:child_process');
const {fs,path,assert,write}=require('./common.cjs');

const [dataArg,reportArg]=process.argv.slice(2);
if(!dataArg||!reportArg){
  console.error('Usage: node content/scripts/template-regression.cjs EDITORIAL_DIR REPORT');
  process.exit(2);
}
const workspace=fs.mkdtempSync(path.join(os.tmpdir(),'hashcrab-model-template-'));
const data=path.resolve(dataArg);
const scripts=path.join(workspace,'scripts');
fs.cpSync(__dirname,scripts,{recursive:true});
const filename=path.join(scripts,'model-copy.cjs');
const original=fs.readFileSync(filename,'utf8');
const run=(argv)=>{
  const p=spawnSync(process.execPath,argv,{cwd:workspace,encoding:'utf8',maxBuffer:16*1024*1024,timeout:30000});
  if(p.error)throw p.error;
  assert(Number.isInteger(p.status),'Node subprocess did not exit normally');
  return p;
};
const preview=()=>{
  const p=run(['-e',
    "const fs=require('node:fs');const writer=require('./scripts/models.cjs');"+
    "const input=JSON.parse(fs.readFileSync(process.argv[1],'utf8'));"+
    "console.log(JSON.stringify(writer.modelArticles(input)));",path.join(data,'sources.json')]);
  assert.equal(p.status,0,p.stderr);
  return JSON.parse(p.stdout);
};
const full=out=>run([path.join(scripts,'prepare.cjs'),'full',data,out]);

// Scope each edit to the selected rendering function. The reviewer, facts
// and case inputs are untouched. Numeric corruptions are derived from actual
// outputs, so the tests do not depend on a particular workload or tariff.
function mutate(fn,search,replacement){
  const start=original.indexOf('function '+fn+'(');
  const finish=original.indexOf('\n}',start);
  const section=original.slice(start,finish);
  assert(start>=0&&finish>start&&section.includes(search),fn+' template hook is absent');
  return original.slice(0,start)+section.replace(search,()=>replacement)+original.slice(finish);
}
const scenarios=[
  ['wrong USD total','costAnswer',"' costs $'+cost","' costs $'+(Number(cost)+0.37).toFixed(2)",/USD totals in the answer/],
  ['wrong cost owner','costAnswer','models[j]+','models[(j+1)%models.length]+',/USD totals in the answer/],
  ['joint cost owner','costAnswer','models[j]+',"models[j]+' and '+models[(j+1)%models.length]+",/USD totals in the answer/],
  ['swapped capacity scenarios','contextAnswer','valid[j][i]','valid[j][1-i]',/Capacity verdict in the answer/],
  ['wrong tool verdict','toolAnswer','valid[j][i]','!valid[j][i]',/API compatibility conclusion in the answer/],
  ['false batch streaming','toolAnswer','Message Batches cannot stream partial output on either','Message Batches can stream partial output on both',/streaming is unavailable/],
  ['wrong tool table verdict','resultCell',"allowed?'Meets condition':'Does not meet condition'","allowed?'Does not meet condition':'Meets condition'",/API compatibility table/],
  ['swapped batch outcomes','batchAnswer','values[j][i]','values[j][1-i]',/Batch or cache conclusion in the answer/],
  ['wrong cache price','batchAnswer','values[j][i]',"values[j][i].replace(/\\$(\\d+\\.\\d+) cached/,(m,amount)=>'$'+(Number(amount)+0.001).toFixed(5)+' cached')",/Batch or cache conclusion in the answer/],
  ['incorrect request unit in answer and table','batchLabel','return quantity(value,batchLabels[kind][1]);',"return kind==='reuse'&&value===1?'1 requests':quantity(value,batchLabels[kind][1]);",/unit or grammatical number/]
];

try{
  const control=preview();
  const clean=path.join(workspace,'control');
  const checked=full(clean);
  assert.equal(checked.status,0,checked.stderr);
  const verified=JSON.parse(fs.readFileSync(path.join(clean,'records.json'),'utf8'));
  assert.equal(verified.filter(r=>r.siteId==='site-b'&&r.review.status==='accepted').length,72);
  const evidence=[];
  for(const [name,fn,old,next,error] of scenarios){
    fs.writeFileSync(filename,mutate(fn,old,next));
    const modified=preview();
    const changes=new Map();
    modified.forEach((article,index)=>{
      const before=control[index];
      assert.equal(article.id,before.id);
      if(article.answer!==before.answer||JSON.stringify(article.sections[0].table)!==JSON.stringify(before.sections[0].table)){
        changes.set(article.id,{before,after:article});
      }
      assert.equal(article.review.status,'draft');
    });
    assert(changes.size>0,name+' fault did not reach an article');
    const rejected=path.join(workspace,'rejected');
    const result=full(rejected);
    const line=result.stderr.split(/\r?\n/).find(s=>s.startsWith('Error: site-b-'))||'';
    assert.notEqual(result.status,0,name+' passed');
    const id=line.match(/Error: (site-b-[a-z0-9-]+):/)?.[1];
    assert(changes.has(id)&&error.test(line),name+' unexpected rejection: '+line);
    assert(!fs.existsSync(path.join(rejected,'records.json'))&&!fs.existsSync(path.join(rejected,'review-receipts.json')),
      name+' wrote an approved article or receipt');
    const {before,after}=changes.get(id);
    evidence.push({name,id,answerBefore:before.answer,answerUnderTest:after.answer,
      unchangedTable:JSON.stringify(before.sections[0].table)===JSON.stringify(after.sections[0].table),
      tableUnderTest:after.sections[0].table,stage:after.review.status,exit:result.status,reason:line});
  }
  write(path.dirname(path.resolve(reportArg)),path.basename(reportArg),
    {schema:'hashcrab-model-template-regressions.v1',control:{accepted:72,exit:0},rejected:evidence});
  console.log('PASS 72 approved control articles and '+evidence.length+' draft renderer failures');
}finally{
  fs.rmSync(workspace,{recursive:true,force:true});
}
