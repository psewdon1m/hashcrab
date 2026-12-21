// Run with Node.js 24 in project root after stage04-check has completed.
// Read-only audit of the original evidence, current run and independent fixtures.
'use strict';
const fs=require('node:fs'), path=require('node:path'), assert=require('node:assert/strict');
const sha=bytes=>require('node:crypto').createHash('sha256').update(bytes).digest('hex');
const out=path.resolve(process.argv[2]),dev=path.resolve('docs/reviews/stage-04/2026-12-17-dev-02');
const get=(root,f)=>fs.readFileSync(path.join(root,f));
const j=(root,f)=>JSON.parse(get(root,f).toString('utf8').replace(/^\uFEFF/,''));
const read=f=>j(out,f+'.json');
function audit(dir) {
  const sums=get(dir,'SHA256SUMS'), entries=sums.toString('utf8').trim().split(/\r?\n/);
  const files=new Set(fs.readdirSync(dir,{recursive:true,withFileTypes:true}).filter(e=>e.isFile()).map(e=>path.relative(dir,path.join(e.parentPath,e.name)).replaceAll('\\','/')));
  assert(files.delete('SHA256SUMS'));
  for(const line of entries) {
    const [,expected,name]=line.match(/^([0-9a-f]{64})  (.+)$/);
    assert(files.delete(name),'missing, duplicate or unexpected filename: '+name);
    assert.equal(sha(get(dir,name)),expected,name);
  }
  assert.equal(files.size,0);
  return {files:entries.length,inventorySha256:sha(sums)};
}
const result={independent:audit(out),developer:audit(dev)};
const manifest=read('release-a/twins-manifest'),verification=read('manifest-verification');
assert.deepEqual(verification,j(dev,'manifest-verification.json'));
assert.deepEqual(verification,read('linux-archive').verification);
assert.deepEqual(verification,read('linux-archive').installation);
assert.equal(verification.manifestHash,manifest.manifestHash);
assert.equal(verification.manifestHash,read('release-b/twins-manifest').manifestHash);
assert.equal(verification.manifestHash,read('archive-unpacked/release/twins-manifest').manifestHash);
const counts=read('summary').counts,checks=read('checks');
assert.deepEqual(counts,{PASS:17,FAIL:0,BLOCKED:0});
assert.deepEqual(checks.map(c=>c.id),Array.from({length:17},(_,i)=>'S'+String(i+1).padStart(2,'0')));
assert.deepEqual(checks.map(c=>c.status),j(dev,'checks.json').map(c=>c.status));
for(const c of checks){assert.equal(c.status,'PASS');assert.ok(c.evidence.length);for(const name of c.evidence)assert(fs.statSync(path.join(out,name)).size>0)}
const approved=j(dev,'full-run-integrity.json');
result.linuxArchive=sha(get(out,'hashcrab-twins-linux-amd64.tar.gz'));
assert.equal(result.linuxArchive,approved.packageSHA256);
result.verify=verification;result.status=read('summary');
const old=read('stage01/result');assert.equal(old.manifestHash,manifest.sourceManifestHash);
assert.equal(read('stage03/result').passed,true);
assert.equal(old.cases.M11.status,'PASS');assert.equal(old.cases.M11.actual.lostFacts,0);
const m12=Object.entries(old.cases).filter(x=>x[0]!=='M11');assert.equal(m12.length,11);assert(m12.every(x=>x[1].status==='PASS'));
result.baseline={manifest:old.manifestHash,m12:m12.length,stage03:true,m11Lost:old.cases.M11.actual.lostFacts};
result.zones={};
for(const zone of ['primary','alternate']){
 const x=read('http-'+zone),e=x.intake;
 for(const [field,n] of Object.entries({routes:855,identicalBodies:81,conditional:855,forbidden:442,redirects:324,indexKeyStatus:200,hostMismatch:421}))assert.equal(x[field],n);
 assert(x.panelStaticFallback&&x.unknownSniRejected&&x.markerRedacted);
 if(zone==='primary')assert(x.readerStaticFallback&&x.readerLogRedacted);
 assert(e.observerRecovered&&e.control200>0&&e.rejectedHost>0&&e.public404>0&&e.public>0);
 assert.equal(e.scope,'OBSERVED');assert.equal(e.decision,'INSUFFICIENT_DATA');
 assert.equal(e.deltaPp,0);assert.equal(e.rejected,0);assert.equal(e.accepted,e.public);assert.equal(e.classified,e.public);
 result.zones[zone]=e;
}
const tests=get(out,'twins-tests.txt').toString('utf8');
const cases=[...tests.matchAll(/--- PASS: TestPublishedPairsThroughEventIntake\/([a-z_\d]+)/g)].map(x=>x[1]).sort();
const reference=j(process.cwd(),'docs/stage-04/metric-cases.json').cases.map(x=>x.id);
assert.deepEqual(cases,[...reference,'provider_dependency'].sort());
result.testedCases=cases;
const perf=read('browser-pair'),loads=read('browser-loads');assert.equal(loads.length,720);
for(const v of ['v0','v1']){
  const samples=loads.filter(r=>r.variant===v);
  assert.equal(samples.length,360);
  assert(samples.every(r=>Number.isFinite(r.lcp)&&r.lcp>0&&Number.isFinite(r.firstByte)));
  for(const p of manifest.pairs){
    assert.deepEqual(samples.filter(s=>s.id===p.pairId).map(s=>s.repetition).sort(),[1,2,3,4,5]);
  }
  for(const k of ['firstByte','html','wire','lcp','cls','headBytes','headParseMS']){
    const nums=samples.map(s=>s[k]).filter(Number.isFinite).sort((a,b)=>a-b);
    assert.equal(nums.length,k.startsWith('head')?72:360);
    assert.equal(nums[Math.ceil(nums.length*.75)-1],perf.p75[v][k]);
  }
}
assert(perf.lcpComplete&&perf.latencyBudgetPassed);
result.perf=perf.p75;
for(const name of ['mcp','mcp-boundaries']){
 const m=read(name);assert(m.recovered&&m.throttled>0);assert.equal(m.fragments,270);assert.equal(m.publications,72);assert.equal(m.resources,345);
 assert.equal(Object.keys(m.extraction).length,4);for(const channel of Object.values(m.extraction))assert.equal(channel.passed,72);
}
assert.equal(read('mcp-boundaries').withdrawnIds,2);
const st=read('stress');assert.equal(st.coreEvents,1000000);assert.equal(st.reconciliationMismatches,0);assert.equal(st.databaseIntegrity,'ok');
result.stress=st;result.panel=read('panel');
console.log(JSON.stringify(result,null,2));
