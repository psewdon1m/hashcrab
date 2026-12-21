// From the project root, pass the path to a freshly built hashcrab executable.
// Only synthetic lab releases and databases inside a temporary directory are used.
'use strict';
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {spawnSync} = require('node:child_process');
const {DatabaseSync} = require('node:sqlite');
const assert = require('node:assert/strict');
const bin = path.resolve(process.argv[2]);
const lab = fs.readFileSync('config/lab.yaml','utf8');
const tmp = fs.mkdtempSync(path.join(os.tmpdir(),'hashcrab-recheck-cli-'));
function run(expected, ...args) {
  const p = spawnSync(bin,args,{cwd:tmp,encoding:'utf8',maxBuffer:16*1024*1024});
  if (p.error) throw p.error;
  assert.notEqual(p.status,null);
  assert.equal(p.status===0,expected,args[0]+' unexpected result '+p.status+' '+p.stderr);
  return p.status;
}
function state(filename) {
  const db=new DatabaseSync(filename,{readOnly:true});
  try {
    return db.prepare("SELECT (SELECT COUNT(*) FROM content_snapshots) snapshots, "+
      "(SELECT COUNT(*) FROM content_snapshot_pages) pages, "+
      "(SELECT public_hostname FROM sites WHERE id='site-a') host, "+
      "(SELECT content_snapshot_id FROM observation_windows WHERE id='repeat') pinned").get();
  } finally { db.close(); }
}
try {
  for (const command of ['prepare','import']) {
    const dir=path.join(tmp,command);
    fs.mkdirSync(dir);
    const database=path.join(dir,'probe.db');
    const one=lab.replace('runtime/hashcrab.db',database.replaceAll('\\','/'));
    assert.ok(one.includes(database.replaceAll('\\','/')));
    const two=one.replace('baseline-content.v1','baseline-content.v2')
                 .replaceAll('content-a.example','alternative-a.example');
    const apply=(name,window,expected)=>run(expected,command,'--config',path.join(dir,name+'.yaml'),'--window',window,
      ...(command==='import'?['--manifest',path.join(dir,name,'corpus-manifest.json')]:
                             ['--root',path.join(dir,name),'--generate=false']));
    for (const [name,config] of Object.entries({one,two})) {
      const yaml=path.join(dir,name+'.yaml');
      fs.writeFileSync(yaml,config);
      run(true,'generate','--config',yaml,'--out',path.join(dir,name));
    }
    apply('one','repeat',true);
    const before=state(database);
    assert.equal(before.snapshots,1);
    assert.equal(before.pages,243);
    assert.equal(before.host,'content-a.example');
    const conflictExit=apply('two','repeat',false);
    const after=state(database);
    const retryExit=apply('one','repeat',true);
    const retry=state(database);
    apply('two','separate',true);
    const control=state(database);
    assert.equal(control.snapshots,2);
    assert.equal(control.pinned,before.pinned);
    const unchanged=[after,retry].every(s=>JSON.stringify(s)===JSON.stringify(before));
    console.log(JSON.stringify({command,before,conflictExit,after,retryExit,retry,control,unchanged}));
    if (!unchanged) process.exitCode=1;
  }
} finally {
  fs.rmSync(tmp,{recursive:true,force:true});
}
