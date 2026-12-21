// Node.js 24. Read a completed stage04-check directory, write only in a new OS temp directory.
// Optional second argument is a private, local, synthetic Nginx log, never included in the result.
'use strict';
const fs = require('node:fs'), os = require('node:os'), path = require('node:path');
const crypto = require('node:crypto'), {spawnSync} = require('node:child_process');
const {DatabaseSync} = require('node:sqlite');
const assert = require('node:assert/strict');
const check = path.resolve(process.argv[2]), release = path.join(check,'release-a');
const read = file => fs.readFileSync(file,'utf8'), json = file => JSON.parse(read(file));
const data = json(path.join(release,'twins-manifest.json'));
const cfg = path.join(check,'archive-unpacked','config.yaml');
const exe = path.join(check,process.platform==='win32'?'hashcrab.exe':'hashcrab');
assert.match(read(cfg),/^\s+path: runtime\/local\.sqlite\s*$/m);
const keys = {HASHCRAB_ENCRYPTION_KEY:crypto.randomBytes(32).toString('base64'),HASHCRAB_FINGERPRINT_KEY:crypto.randomBytes(32).toString('base64')};
const root = fs.mkdtempSync(path.join(os.tmpdir(),'hashcrab-independent-'));
const t = data.publishedAt;
function run(cwd,cmd,...args) {
  const p = spawnSync(exe,[cmd,'--config',cfg,...args],{cwd,env:{...process.env,...keys},encoding:'utf8',timeout:60000});
  if(p.error) throw p.error;
  return {code:p.status,value:p.stdout.trim()?JSON.parse(p.stdout):null};
}
function ok(r){assert.equal(r.code,0);return r.value;}
const init = cwd => run(cwd,'twins-import','--root',release,'--window','local-audit');
const report = cwd => run(cwd,'twins-metric','--window','local-audit','--format','json');
function fresh() {
  const cwd=fs.mkdtempSync(path.join(root,'case-'));ok(init(cwd));return cwd;
}
const dbFile = cwd => path.join(cwd,'runtime','local.sqlite');
const result={};
const html = p=>read(path.join(release,'hosts',p.host,p.path,'index.html'));
const pages = data.pages.filter(p=>p.variant==='v1');
const v0 = new Map(data.pages.filter(p=>p.variant==='v0').map(p=>[p.path,p]));
const articles = pages.filter(p=>p.kind==='article');
const plan=json(path.join(__dirname,'../../../stage-04/twin-plan.json'));
const compare=(s,re)=>s.match(re)?.[1];
const title = x=>compare(x,/<title>(.*?)<\/title>/s);
const body = x=>compare(x,/(<body\b.*?<\/body>)/s);
const article = x=>compare(x,/(<article class="article-body">.*?<\/article>)/s);
const digest = x=>crypto.createHash('sha256').update(x).digest('hex');
const llms=read(path.join(release,'hosts',pages[0].host,'llms.txt'));
const links = [...llms.matchAll(/\]\((https:\/\/[^)]+)\)/g)].map(m=>new URL(m[1]).pathname);
const descriptions = articles.filter(p=>title(html(p))===compare(html(p),/<meta name="description" content="([^"]*)">/));
result.pages={bodyMatches:pages.filter(p=>body(html(p))===body(html(v0.get(p.path)))&&body(html(p))).length,
  approvedArticles:articles.filter(p=>digest(article(html(p)))===plan.pairs.find(a=>a.path===p.path).localArticleSha256).length,
  articlesWithSameTitleAndDescription:descriptions.length,firstExample:descriptions[0]?.path,
  sameTitleAcrossTwins:articles.filter(p=>title(html(p))===title(html(v0.get(p.path)))).length,
  llmsArticles:articles.filter(p=>links.includes(p.path)).length,
  missingTrustPages:pages.filter(p=>p.kind==='trust'&&!links.includes(p.path)).map(p=>p.path)};
const cwd=fresh();
const db=new DatabaseSync(dbFile(cwd));
const row=db.prepare('SELECT pair_id FROM twins_pairs ORDER BY pair_id LIMIT 1').get();
// Failure injection in disposable data only. No existing database is opened for writing.
db.prepare('UPDATE twins_pairs SET v0_id=? WHERE pair_id=?').run('wrong-id-fixture',row.pair_id);
db.close();
const repeat=init(cwd), after=report(cwd);
const view=new DatabaseSync(dbFile(cwd),{readOnly:true});
result.mapping={repeatImportExit:repeat.code,metricExit:after.code,decision:after.value?.coverage?.decision,
  incorrectRows:view.prepare("SELECT count(*) n FROM twins_pairs WHERE v0_id='wrong-id-fixture'").get().n};
view.close();
const base={schema:'twins-external.v1',source:'google-search',scope:'url',state:'available',receivedAt:t,periodFrom:'2000-01-01',periodUntil:'2000-01-02',timezone:'UTC',
  rows:[{url:'https://'+articles[0].host+articles[0].path,impressions:41,clicks:2}]};
const ext=fresh();
function imported(snapshot) {
  const file=path.join(ext,'input.json');fs.writeFileSync(file,JSON.stringify(snapshot));
  return run(ext,'twins-external-import','--window','local-audit','--input',file).code;
}
result.outsidePeriod={windowStart:t,sourcePeriod:[base.periodFrom,base.periodUntil],importExit:imported(base)};
const p=articles[0];
const common={schema:'edge_raw_event.v1',timestamp:t,httpVersion:'HTTP/1.1',method:'GET',status:200,responseBytes:60,latencyMs:0,requestTimeSeconds:0.01,
  trafficOrigin:'internal',originReason:'loopback',originPolicyVersion:'twins-origin.v1',experimentId:data.experimentId,
  edgePolicyVersion:data.policyVersion,contentSnapshotVersion:data.snapshotVersion};
const roles=data.hosts, control=roles.find(r=>r.role==='control');
let hit={...common,siteId:p.siteId,hostname:p.host,pageId:p.pageId,path:p.path,routeClass:'content_html',representation:'html'};
let admin={...common,siteId:control.siteId||'',hostname:control.host,pageId:'',path:'/operator',routeClass:'admin',representation:'none'};
if(process.argv[3]){
  const requests=read(process.argv[3]).trim().split(/\r?\n/).map(JSON.parse);
  hit=requests.find(x=>x.routeClass==='content_html'&&x.status===200&&x.method==='GET'&&x.pageId===p.pageId);
  admin=requests.find(x=>x.routeClass==='admin'&&x.status===200&&x.method==='GET');
  assert(hit&&admin);
  result.logInput='captured-local-nginx';
} else result.logInput='reconstructed';
const rowOf=(x,id)=>({...x,timestamp:t,requestId:'local-test-'+id,sourceIp:'127.0.0.1',userAgent:'HashCrabReference',trafficOrigin:'internal',originReason:'loopback'});
function evaluate(events) {
  const dir=fresh(),f=path.join(dir,'input.ndjson');
  fs.writeFileSync(f,events.map((x,i)=>JSON.stringify(rowOf(x,i))+'\n').join(''));
  const batch=ok(run(dir,'ingest','--path',f))[0];
  const db=new DatabaseSync(dbFile(dir),{readOnly:true});
  const rejected=db.prepare('select sanitized_error_message as reason from ingestion_dead_letters').all();db.close();
  const m=ok(report(dir));
  return {lines:batch.Lines,inserted:batch.Inserted,rejected,scope:m.quality.scope,decision:m.coverage.decision};
}
result.articleOnly=evaluate([hit]);
result.articleAndAdmin=evaluate([hit,admin]);
// Direct loopback check of the input schema published in tools/list.
async function testReader(){
  const net=require('node:net'),http=require('node:http');
  const dir=fs.mkdtempSync(path.join(root,'reader-'));
  const sock=net.createServer();
  await new Promise((yes,no)=>sock.once('error',no).listen(0,'127.0.0.1',yes));
  const port=sock.address().port; await new Promise(ok=>sock.close(ok));
  const config=path.join(dir,'local.yaml');
  const address='127.0.0.1:'+port;
  const fixture=read(cfg).replace(/public_listen: [^\r\n]+/,'public_listen: '+address);
  assert(fixture.includes('public_listen: '+address));
  fs.writeFileSync(config,fixture);
  for (const name of ['editorial','twin-plan.json']) fs.cpSync(path.join(path.dirname(cfg),name),path.join(dir,name),{recursive:true});
  const child=require('node:child_process').spawn(exe,['twins-reader','--config',config,'--root',release],{cwd:dir,stdio:'ignore',windowsHide:true});
  const endpointHost=articles[0].host;
  const request=(method,args)=>new Promise((yes,no)=>{
    const v='2026-07-28',name='list_publications';
    const params={_meta:{'io.modelcontextprotocol/protocolVersion':v,'io.modelcontextprotocol/clientInfo':{name:'local-check',version:'1.0'},'io.modelcontextprotocol/clientCapabilities':{}}};
    const headers={Host:endpointHost,Accept:'application/json, text/event-stream','Content-Type':'application/json','MCP-Protocol-Version':v,'Mcp-Method':method};
    if(args){headers['Mcp-Name']=name;Object.assign(params,{name,arguments:args});}
    const req=http.request({host:'127.0.0.1',port,path:'/mcp',method:'POST',headers,timeout:3000},res=>{
      let s='';res.on('data',part=>s+=part);res.on('end',()=>yes({status:res.statusCode,...JSON.parse(s)}));
    });
    req.on('error',no);req.on('timeout',()=>req.destroy(new Error('timeout')));
    req.end(JSON.stringify({jsonrpc:'2.0',id:1,method,params}));
  });
  try{
    let schema;
    for(let i=0;i<90;i++){
      try{schema=await request('tools/list');break;}catch(e){if(e.code!=='ECONNREFUSED')throw e;}
      await new Promise(r=>setTimeout(r,100));
    }
    assert.equal(schema?.status,200);
    const tool=schema.result.tools.find(t=>t.name==='list_publications');
    result.listPublications={limit:tool.inputSchema.properties.limit,cases:[]};
    for(const args of [{},{limit:1},{limit:0},{limit:null},{limit:37}]){
      const r=await request('tools/call',args);
      result.listPublications.cases.push({args,status:r.status,items:r.result?.structuredContent?.items?.length,code:r.error?.code});
    }
  }finally{child.kill();}
}
testReader().then(()=>console.log(JSON.stringify(result,null,2))).catch(e=>{console.error(e);process.exitCode=1;});
