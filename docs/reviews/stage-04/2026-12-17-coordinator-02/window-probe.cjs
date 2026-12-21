// Independent local smoke test. Requires Node.js 24, the working tree and the stage04-check output.
'use strict';
const fs=require('node:fs'), path=require('node:path'), os=require('node:os'), assert=require('node:assert/strict');
const {spawnSync}=require('node:child_process'), {randomBytes}=require('node:crypto');
const input=path.resolve(process.argv[2]),root=path.join(input,'release-a');
const bin=path.join(input,process.platform==='win32'?'hashcrab.exe':'hashcrab');
const m=JSON.parse(fs.readFileSync(path.join(root,'twins-manifest.json'),'utf8'));
assert(m.hosts.every(s=>s.host.endsWith('.example')));
const temp=fs.mkdtempSync(path.join(os.tmpdir(),'hc4-local-replay-'));
const cfg=path.join(temp,'local.yaml'),window='independent-test',stage=['--window',window],site=path.resolve('content').replaceAll('\\','/');
const config=fs.readFileSync('config/lab.twins.yaml','utf8').replaceAll('../content/',site+'/')
 .replace(/(\n    - id: openai\r?\n)/,'$1      networks:\n        - {cidr: 192.0.2.0/28, agent_id: "openai:oai-searchbot"}\n')
 .replace(/(\n    - id: perplexity\r?\n)/,'$1      networks:\n        - {cidr: 198.51.100.0/28, agent_id: "perplexity:bot"}\n');
assert.match(config,/path: runtime\/twins\/observation.db/);
assert.ok(config.includes('192.0.2.0/28')&&config.includes('198.51.100.0/28'));
fs.writeFileSync(cfg,config);
const env={...process.env,HASHCRAB_ENCRYPTION_KEY:randomBytes(32).toString('base64'),HASHCRAB_FINGERPRINT_KEY:randomBytes(32).toString('base64')};
function run(command,args=[],fail=false){
 const r=spawnSync(bin,[command,'--config',cfg,...args],{cwd:temp,encoding:'utf8',env,timeout:40000,maxBuffer:4e6});
 if(r.error)throw r.error;
 if(fail){assert.notEqual(r.status,0);return r.stderr.trim()}
 assert.equal(r.status,0,command+' '+r.stderr);
 return r.stdout.trim()?JSON.parse(r.stdout):null;
}
const day=86400000,at=ms=>new Date(Date.parse(m.publishedAt)+ms).toISOString();
const data={fixture:true,manifest:m.manifestHash};
const evidence=path.join(temp,'approval.json');
const approved={mode:'local',manifestHash:m.manifestHash,hosts:m.hosts,tls:true,intake:true,isolation:true,barrier:true,checkedAt:at(-1000)};
fs.writeFileSync(evidence,JSON.stringify(approved));
run('twins-import',[...stage,'--root',root]);
const ready=run('twins-admit',[...stage,'--root',root,'--evidence',evidence,'--fixture-at',at(0)]);
assert.equal(ready.state,'READY');
data.badApproval=run('twins-open',[...stage,'--approval','invalid-local-fixture','--fixture-at',at(0)],true);
data.opened=run('twins-open',[...stage,'--approval',ready.sha256,'--fixture-at',at(0)]).state;
const articles=m.pages.filter(p=>p.variant&&p.kind==='article'),events=[];
function add(idx,side,ms,extra={}){
 const p=articles.find(x=>x.pageId===m.pairs[idx][side+'PageId']);assert(p);
 const second=idx%2!==0;
 events.push({schema:'edge_raw_event.v1',requestId:'independent-'+events.length,timestamp:at(ms),siteId:p.siteId,hostname:p.host,method:'GET',httpVersion:'HTTP/1.1',path:p.path,routeClass:'content_html',representation:'html',status:200,responseBytes:700,latencyMs:11,userAgent:second?'PerplexityBot':'OAI-SearchBot',sourceIp:second?'198.51.100.2':'192.0.2.2',trafficOrigin:'external',originReason:'isolated-fixture',originPolicyVersion:'twins-origin.v1',pageId:p.pageId,experimentId:m.experimentId,edgePolicyVersion:m.policyVersion,contentSnapshotVersion:m.snapshotVersion,...extra});
}
for(let i=0;i<28;i++) add(i,'v1',i*1000);
for(let i=0;i<13;i++) add(i,'v0',i*1000);
for(let i=28;i<32;i++) add(i,'v0',28*day-1);
add(0,'v1',day);events.push(events[0]);
add(32,'v0',-1);add(33,'v1',28*day);add(34,'v0',0,{trafficOrigin:'synthetic'});
add(35,'v1',2000,{status:304});add(36,'v1',2000,{method:'HEAD'});
const machine=m.routes.find(r=>r.pageId===m.pairs[37].v1PageId&&r.routeClass==='content_markdown');
add(37,'v1',2000,{path:machine.path,routeClass:machine.routeClass,representation:machine.representation});
const log=path.join(temp,'local.ndjson');
fs.writeFileSync(log,events.map(e=>JSON.stringify(e)+'\n').join(''));
data.intake=run('ingest',['--path',log])[0];assert.equal(data.intake.Duplicates,1);
run('classify');
const report=()=>run('twins-metric',stage);
const observed=report(), c=observed.coverage;
data.cells=c.cells;data.coverage=[c.v1,c.v0,c.union];data.providers=c.providers;data.deltaPp=c.deltaPp;data.decision=c.decision;
assert.deepEqual(c.cells,{n11:13,n10:15,n01:4,n00:40});
assert.deepEqual(data.coverage,[28,17,32]);assert.equal(c.providers,2);assert.equal(c.decision,'V1_HIGHER');
assert.equal(observed.discovery.v1.repeatedOnAnotherDay,1);
data.secondary={v1:observed.secondary.variants.v1.completeArticleUnion,v0:observed.secondary.variants.v0.completeArticleUnion};
assert.deepEqual(data.secondary,{v1:29,v0:17});
data.earlyFreeze=run('twins-freeze',[...stage,'--fixture-at',at(28*day-1)],true);
const freeze=()=>run('twins-freeze',[...stage,'--fixture-at',at(28*day)]).sha256;
data.frozen=freeze();assert.equal(freeze(),data.frozen);
const closed=report();assert.equal(closed.window.state,'CLOSED');assert.equal(closed.preliminary,false);
const external=path.join(temp,'bing-local.json');
const snapshot={schema:'twins-external.v1',source:'bing-ai',scope:'site',state:'available',receivedAt:at(35*day),periodFrom:at(0).slice(0,10),periodUntil:at(28*day-1).slice(0,10),timezone:'UTC',rows:[{site:articles[0].host,citations:7}]};
const sendSnapshot=()=>run('twins-external-import',[...stage,'--input',external]).sha256;
fs.writeFileSync(external,JSON.stringify(snapshot));const x=sendSnapshot();assert.equal(sendSnapshot(),x);assert.deepEqual(report(),closed);
data.lateSnapshotKeptReport=true;
fs.writeFileSync(external,JSON.stringify({...snapshot,periodUntil:at(28*day).slice(0,10)}));
data.pastEnd=run('twins-external-import',[...stage,'--input',external],true);
data.status='PASS';
console.log(JSON.stringify(data,null,2));
