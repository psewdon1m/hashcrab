const {fs,path,assert,from,section,table,article,source,hash} = require('./common.cjs');
const cases=require('./web-cases.cjs');
const prefixes={h:'html.elements',g:'html.global_attributes',c:'css.properties',s:'css.selectors',r:'css.at-rules',t:'css.types',q:'css.at-rules.media',a:'api',j:'javascript.builtins',feature:'javascript'};
const browsers={chrome:'Chrome',firefox:'Firefox',safari:'Safari',safari_ios:'Safari on iOS'};
const expected='33763b653985fca76f8058703357642a8b0c02fa573aa3bf01752744fff045eb';

function pathFor(token) {
  const [key,tail]=token.split(':');
  assert(prefixes[key]&&tail,token);
  return prefixes[key]+'.'+tail;
}
function full(entry) {
  return entry && !Array.isArray(entry) && /^\d+(?:\.\d+)*$/.test(entry.version_added) &&
    !entry.version_removed && !entry.version_last && !entry.partial_implementation &&
    !entry.flags && !entry.prefix && !entry.alternative_name && !entry.impl_url;
}
function compare(a,b){
  const x=a.split('.').map(Number), y=b.split('.').map(Number);
  for(let n=0;n<Math.max(x.length,y.length);n++){
    const diff=(x[n]||0)-(y[n]||0);
    if(diff) return diff;
  }
  return 0;
}
function floors(paths,facts){
  return Object.keys(browsers).map(browser=>{
    const all=paths.map(p=>[p,facts[p].support[browser].version_added]);
    const floor=all.reduce((max,[,v])=>compare(v,max)>0?v:max,'0');
    const limiting=all.filter(([,v])=>compare(v,floor)===0).map(([p])=>p);
    const sorted=all.map(([,v])=>v).sort((a,b)=>b.localeCompare(a,'en',{numeric:true}));
    assert.equal(compare(sorted[0],floor),0);
    return {browser,floor,limiting};
  });
}
function web(directory){
  const raw=fs.readFileSync(path.join(directory,'package','data.json'));
  const retrievedAt=fs.statSync(path.join(directory,'bcd.tgz')).mtime.toISOString();
  assert.equal(hash(raw),expected);
  const bcd=JSON.parse(raw);
  assert.equal(bcd.__meta.version,'8.1.13');
  const facts={}, invalid=new Set();
  for(const [,set] of Object.entries(cases)){
    for(const [,,,,original,alternate] of set){
      for(const token of new Set((original+' '+alternate).split(' '))){
        const key=pathFor(token);
        if(facts[key]||invalid.has(token))continue;
        const node=key.split('.').reduce((p,part)=>p?.[part],bcd)?.__compat;
        if(!node||node.status?.experimental!==false||node.status?.deprecated!==false||
          Object.keys(browsers).some(b=>!full(node.support?.[b]))){
          console.error(token,key,node?JSON.stringify(Object.fromEntries(Object.keys(browsers).map(b=>[b,node.support?.[b]]))).slice(0,350):'missing');
          invalid.add(token);
          continue;
        }
        facts[key]={status:node.status,support:Object.fromEntries(Object.keys(browsers).map(b=>[b,node.support[b]]))};
      }
    }
  }
  assert.equal(invalid.size,0,'Unsupported, conditional or missing BCD paths');
  return [source({id:'mdn-bcd',publisher:'MDN Browser Compatibility Data',title:'Browser Compatibility Data 8.1.13',
    url:'https://github.com/mdn/browser-compat-data/releases/tag/v8.1.13',version:'8.1.13',terms:'CC0-1.0',
    termsUrl:'https://github.com/mdn/browser-compat-data/blob/v8.1.13/LICENSE',attribution:'MDN Browser Compatibility Data contributors (CC0).',
    raw,facts,retrievedAt})];
}
function articles(sources) {
  const facts=sources[0].facts, result=[];
  for(const [hub,set] of Object.entries(cases)){
    for(const [slug,label,goal,fallback,before,after] of set){
      const features=before.split(' ').map(pathFor);
      const simpler=after.split(' ').map(pathFor);
      assert.equal(new Set(simpler).size,simpler.length,slug+' duplicate alternate dependency');
      const original=floors(features,facts), changed=floors(simpler,facts);
      assert(new Set(features).size===features.length && features.length>=3);
      const differences=original.flatMap((floor,index)=>compare(floor.floor,changed[index].floor)!==0?
        [browsers[floor.browser]+' '+floor.floor+' → '+changed[index].floor]:[]);
      const title=label+': browser version requirements';
      const short=p=>p.replace(/^(api|javascript\.builtins|html\.elements|css\.[^.]+)\./,'');
      const limits=original.map(r=>browsers[r.browser]+' '+r.floor).join(', ');
      const answer=goal+' The BCD floors are '+limits+'. The alternative '+
        (differences.length?'changes '+differences.join(', ')+'.':'leaves the four version floors unchanged.');
      const rows=original.map((item,i)=>[browsers[item.browser],item.floor,item.limiting.map(short).join(', '),
        changed[i].floor,changed[i].limiting.map(short).join(', ')]);
      result.push(article({site:'site-a',hub,slug,title,question:'What browser versions does this implementation require for '+label.toLowerCase()+'?',
        answer,sections:[
          section('thresholds','Required browser versions','Find each feature under its cited BCD path. Compare its support version numerically by component. The highest minimum applies to a browser, with ties retained.',
            table('Original implementation and simpler variant',['Browser','Original minimum version','Limiting features','Simpler minimum version','Simpler limiting features'],rows)),
          section('dependencies','Dependencies by implementation','Each row lists the complete set of BCD entries used in that calculation.',
            table('Exact BCD paths',['Implementation','BCD paths'],[['Original',features.join(', ')],['Alternative',simpler.join(', ')]])),
          section('fallback','What the alternative changes',fallback)],
        limitations:'These floors come from unqualified BCD entries. They do not test interactions in real browsers, establish device-specific behavior or turn an absent record into evidence of no support.',
        refs:[...new Set([...features,...simpler])].map(p=>from('mdn-bcd',p)),
        review:'Numeric sort and maximum reduction agreed for '+limits+'. Simpler floor: '+changed.map(r=>browsers[r.browser]+' '+r.floor).join(', ')+'.'}));
    }
  }
  return result;
}
module.exports={web,articles,full,compare,floors};
