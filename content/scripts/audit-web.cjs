const {assert}=require('./common.cjs');
const cases=require('./web-cases.cjs');

const families={
  a:'api',h:'html.elements',g:'html.global_attributes',c:'css.properties',s:'css.selectors',r:'css.at-rules',
  t:'css.types',q:'css.at-rules.media',j:'javascript.builtins',feature:'javascript'
};
const display={chrome:'Chrome',firefox:'Firefox',safari:'Safari',safari_ios:'Safari on iOS'};
const browserOrder=Object.keys(display);

// A fixed-width numerical version component sorts in order independently of
// the generator's numeric max reduction. Zero components normalize ties.
const key=v=>v.split('.').map(x=>x.padStart(6,'0')).concat(['000000','000000','000000']).slice(0,4).join('.');
function dependencies(text){
  return text.split(/\s+/).map(word=>{
    const separator=word.indexOf(':');
    const family=families[word.substring(0,separator)];
    assert(family,'Unknown planned BCD family');
    return family+'.'+word.substring(separator+1);
  });
}
const short=p=>p.replace(/^(api|javascript\.builtins|html\.elements|css\.[^.]+)\./,'');

function verifyWeb(record,fact) {
  const plan=cases[record.hubId].find(row=>'site-a-'+row[0]===record.id);
  assert(plan,'Expected a reviewed dependency plan');
  const [,label,goal,fallback,before,after]=plan;
  const original=dependencies(before), alternate=dependencies(after);
  assert.equal(record.title,label+': browser version requirements');
  assert.equal(record.question,'What browser versions does this implementation require for '+label.toLowerCase()+'?');
  assert.deepEqual(record.sections.find(s=>s.id==='dependencies').table.rows,
    [['Original',original.join(', ')],['Alternative',alternate.join(', ')]],'Complete original and alternate BCD paths');
  assert.equal(record.sections.find(s=>s.id==='fallback').text,fallback,'Replacement action differs from plan');
  assert.equal(record.limitations,'These floors come from unqualified BCD entries. They do not test interactions in real browsers, establish device-specific behavior or turn an absent record into evidence of no support.');
  const union=[...new Set([...original,...alternate])].sort();
  for(const claim of record.claims){
    assert(claim.inputs.every(ref=>ref.sourceId==='mdn-bcd'));
    assert.deepEqual(claim.inputs.map(ref=>ref.locator).sort(),union,'Evidence must cite both implementations');
  }
  function floor(paths,browser) {
    const supports=paths.map(locator=>{
      const factEntry=fact('mdn-bcd',locator);
      const entry=factEntry.support[browser];
      assert(!Array.isArray(entry)&&entry&&/^\d+(\.\d+)*$/.test(entry.version_added),locator+' '+browser+' ambiguous support');
      assert.equal(factEntry.status.experimental,false);
      assert.equal(factEntry.status.deprecated,false);
      for(const condition of ['flags','prefix','alternative_name','partial_implementation','version_removed','version_last','impl_url']){
        assert(!entry[condition],locator+' '+browser+' conditional support');
      }
      return {locator,version:entry.version_added};
    });
    const rank=supports.toSorted((a,b)=>key(b.version).localeCompare(key(a.version)));
    const version=rank[0].version;
    return {version,limiting:supports.filter(s=>key(s.version)===key(version)).map(s=>s.locator)};
  }
  const evidence=browserOrder.map(browser=>({browser,original:floor(original,browser),alternate:floor(alternate,browser)}));
  const rows=evidence.map(({browser,original,alternate})=>[
    display[browser],original.version,original.limiting.map(short).join(', '),alternate.version,alternate.limiting.map(short).join(', ')
  ]);
  assert.deepEqual(record.sections[0].table.rows,rows,'Four threshold calculations and all limiting entries, including ties');
  const differences=evidence.filter(r=>key(r.original.version)!==key(r.alternate.version));
  const versions=evidence.map(r=>display[r.browser]+' '+r.original.version).join(', ');
  const delta=differences.map(r=>display[r.browser]+' '+r.original.version+' → '+r.alternate.version).join(', ');
  assert.equal(record.answer,goal+' The BCD floors are '+versions+'. The alternative '+
    (delta?'changes '+delta+'.':'leaves the four version floors unchanged.'),'Compatibility conclusion in the answer');
  return {question:record.question,original,alternate,action:fallback,thresholds:evidence};
}
module.exports={verifyWeb};
