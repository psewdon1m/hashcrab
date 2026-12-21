const os=require('node:os');
const {spawnSync}=require('node:child_process');
const {fs,path,assert,canonical,hash,write}=require('./common.cjs');

const [binaryArgument,configArgument,dataArgument,reportArgument]=process.argv.slice(2);
if(!binaryArgument||!configArgument||!dataArgument||!reportArgument){
  console.error('Usage: node content/scripts/regression-cli.cjs BINARY CONFIG EDITORIAL_DIR REPORT');
  process.exit(2);
}
const exe=path.resolve(binaryArgument), workspace=fs.mkdtempSync(path.join(os.tmpdir(),'hashcrab-review-gate-'));
const relative=(...p)=>path.join(workspace,...p);
const config=relative('local.yaml');
const data=relative('editorial');
const sourcesFile=path.join(data,'sources.json'), recordsFile=path.join(data,'records.json');
const read=file=>JSON.parse(fs.readFileSync(file,'utf8'));
const report={schema:'hashcrab-review-regressions.v2',synthetic:true,checks:{}};
function run(executable,args){
  const result=spawnSync(executable,args,{cwd:workspace,encoding:'utf8',maxBuffer:16*1024*1024,
    timeout:30000,env:{...process.env,GOPROXY:'off',GOSUMDB:'off'}});
  if(result.error)throw result.error;
  assert(Number.isInteger(result.status),'Subprocess exited without a status');
  const lines=result.stderr.trim().split(/\r?\n/);
  const diagnosis=lines.find(line=>/^(?:Error|AssertionError)\b|\bERROR\b/.test(line))||lines[0];
  return {exit:result.status,diagnosis:diagnosis.replaceAll(workspace,'<test-copy>')};
}
function quality(label){
  const out=relative(label+'.json');
  const result=run(exe,['content-check','--config',config,'--report',out]);
  return {...result,issues:read(out).issues};
}
const generate=label=>{
  const out=relative(label);
  const result=run(exe,['generate','--config',config,'--out',out]);
  return {...result,releaseExists:fs.existsSync(path.join(out,'corpus-manifest.json'))};
};
try{
  fs.cpSync(path.resolve(dataArgument),data,{recursive:true});
  fs.cpSync(path.join(__dirname),relative('scripts'),{recursive:true});
  const raw=fs.readFileSync(configArgument,'utf8');
  assert.match(raw,/^  directory:/m);
  fs.writeFileSync(config,raw.replace(/^  directory:.*$/m,'  directory: editorial'));
  const records=read(recordsFile), sources=read(sourcesFile);
  const articleID='site-b-ticket-tags';
  const original=records.find(r=>r.id===articleID);
  assert.match(original.answer,/\$12\.00/);
  report.checks.control=quality('valid');
  assert.equal(report.checks.control.exit,0);

  const changed=structuredClone(records);
  const bad=changed.find(r=>r.id===articleID);
  bad.answer=bad.answer.replace('$12.00','$999.00');
  bad.claims.find(claim=>claim.anchor==='answer').text=bad.answer;
  const {review,...article}=bad;
  review.contentHash=hash(canonical(article));
  write(data,'records.json',changed);
  const wrong=quality('wrong-answer');
  const direct=generate('wrong-answer-release');
  assert(wrong.exit!==0&&wrong.issues.some(i=>i.id===articleID&&i.code==='stale-review-receipt'));
  assert(direct.exit!==0&&!direct.releaseExists);
  report.checks.changedAnswer={quality:wrong,generate:direct,tableAmount:bad.sections[0].table.rows[0].at(-1)};

  write(data,'records.json',records);
  const model=relative('scripts','models.cjs');
  const baseline=fs.readFileSync(model,'utf8');
  const marker="result.push(article({site:'site-b'";
  assert(baseline.includes(marker));
  fs.writeFileSync(model,baseline.replace(marker,()=> "if (slug==='ticket-tags') answer=answer.replace('$12.00','$999.00');\n    "+marker));
  const poisoned=relative('poisoned-draft');
  const draft=run(process.execPath,[relative('scripts','prepare.cjs'),'full',data,poisoned]);
  assert(draft.exit!==0&&draft.diagnosis.includes(articleID)&&!fs.existsSync(path.join(poisoned,'records.json')),
    JSON.stringify(draft));
  report.checks.poisonedDraft=draft;
  fs.writeFileSync(model,baseline);

  const pricing=sources.find(s=>s.sourceId==='claude-pricing');
  const rate=pricing.facts['claude-haiku-4-5-20251001'];
  rate.input=2;
  pricing.factsHash=hash(canonical(pricing.facts));
  write(data,'sources.json',sources);
  const stale=quality('stale-price');
  const blocked=generate('stale-price-release');
  assert(stale.exit!==0&&stale.issues.some(i=>i.id===articleID&&i.code==='stale-review'));
  assert(blocked.exit!==0&&!blocked.releaseExists);
  report.checks.changedRate={qualityExit:stale.exit,generate:blocked,affected:stale.issues.filter(i=>i.code==='stale-review').map(i=>i.id)};

  const refresh=run(process.execPath,[relative('scripts','prepare.cjs'),'full',data,data]);
  assert.equal(refresh.exit,0,JSON.stringify(refresh));
  const newAnswer=read(recordsFile).find(r=>r.id===articleID).answer;
  assert.match(newAnswer,/\$22\.20/);
  const refreshed=quality('reviewed-price'), release=generate('reviewed-price-release');
  assert(refreshed.exit===0&&release.exit===0&&release.releaseExists,JSON.stringify({refreshed,release}));
  report.checks.recheckedRate={qualityExit:refreshed.exit,generate:release,newAnswer};
  write(path.dirname(path.resolve(reportArgument)),path.basename(reportArgument),report);
}finally{
  fs.rmSync(workspace,{recursive:true,force:true});
}
