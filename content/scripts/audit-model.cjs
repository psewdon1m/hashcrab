const {assert}=require('./common.cjs');
const cases=require('./model-cases.cjs');
const display=require('./audit-model-text.cjs');
const prose=require('./audit-model-prose.cjs');

const ids={H:'claude-haiku-4-5-20251001',S:'claude-sonnet-4-6',O:'claude-opus-4-8',N:'claude-sonnet-5-5'};
const aliases=new Map([
  ['claude-haiku-4-5-20251001','Haiku 4.5'],['claude-sonnet-4-6','Sonnet 4.6'],
  ['claude-opus-4-8','Opus 4.8'],['claude-sonnet-5-5','Sonnet 5.5']
]);
const grouped=n=>n.toLocaleString('en-US');
const formatUnits=(n,scale=8)=>{
  assert(Number.isSafeInteger(n),'Unsafe decimal input');
  const s=String(Math.abs(n)).padStart(scale+1,'0');
  return (n<0?'-':'')+s.slice(0,-scale)+'.'+s.slice(-scale).replace(/0+$/,'').padEnd(2,'0');
};
const rate100=rate=>{
  const n=Math.round(rate*100);
  assert.equal(n/100,rate,'Pricing rate must express hundredths of USD per million tokens');
  return n;
};
const projected=(n,rate)=>n*rate100(rate);
const rounded=n=>(Math.round(n/1e6)/100).toFixed(2);
const displayMoney=(n,scale)=>'$'+formatUnits(n,scale);

function budgetEvidence(slug,models,a,b) {
  const available=w=>models.find(m=>m.context>=w[0]+w[1]&&m.output>=w[1]);
  const A=available(a), B=available(b);
  const cost=(w,m)=>projected(w[0],m.input)+projected(w[1],m.out);
  const p=cost(a,A), q=cost(b,B), delta=q-p;
  switch(slug){
  case 'ticket-tags': return [displayMoney(p*9+q,9)];
  case 'summaries': return [displayMoney(delta)];
  case 'contract-cards': return [String(b[0]+b[1]-A.context),displayMoney(q*b[2])];
  case 'caption-redrafts': return [displayMoney(projected(b[1],A.out)),displayMoney(projected(a[1],A.out))];
  case 'data-dictionary': return [String(Math.floor(p/q))];
  case 'policy-extract': return [String(A.output),grouped(b[1])];
  case 'image-alt-budget': return [displayMoney(delta*b[2])];
  case 'localized-ui': return [String(b[2]/a[2]),'25',displayMoney(q*b[2]*25,10)];
  case 'grants': return [displayMoney(delta),'5',displayMoney(delta*b[2]*5,10)];
  case 'transcript-index': return [String(A.context-b[0]),grouped(b[1]),String(b[0]+b[1]-A.context)];
  case 'cli-examples': return [displayMoney(projected(b[1]-a[1],A.out))];
  case 'metadata-reruns': return [String(b[2]-a[2]),displayMoney((b[2]-a[2])*q),displayMoney(q)];
  case 'record-linkage': return [displayMoney(p*a[2]),displayMoney(q*b[2])];
  case 'doc-tables': return [grouped(b[1]),String(b[1]-A.output)];
  case 'meeting-followup':
  case 'incident-reports': return [...(slug==='incident-reports'?[String(b[2])]:[]),displayMoney(p*a[2]+q*b[2])];
  case 'glossary-refresh': return [String(Math.floor(p/q))];
  case 'catalog-qa': return [displayMoney(p*b[2]),displayMoney(q*b[2])];
  default: throw Error(slug);
  }
}

function capacityEvidence(slug,model,input,out,other) {
  const [a,b]=model;
  const room=m=>m.context-input;
  const cap=m=>Math.min(room(m),m.output);
  switch(slug){
  case 'transcript-appendix': return [room(a),cap(a),other];
  case 'incident-timeline': return [room(a)-out,other];
  case 'legal-clauses': return [-room(a)];
  case 'style-glossary': return [cap(a),other-cap(a)];
  case 'migration-diffs': return [out-a.output];
  case 'contract-retrieval': return [cap(a),out,out-cap(a)];
  case 'field-manual': return [-room(a)];
  case 'ontology': return [cap(b)];
  case 'ticket-history': return [cap(a)-out,other-cap(a)];
  case 'reviewer-annotations': return [out,out-cap(b),other];
  case 'labeled-examples': return [cap(a)];
  case 'catalog-reconciliation': return [-room(a)];
  case 'long-form-storyboard': return [b.output-a.output,other];
  case 'parallel-briefs': return [cap(a),cap(a)-out];
  case 'release-diagnostics': return [cap(b),out-cap(b),other];
  case 'chapter-index': return [cap(a)];
  case 'validation-notes': return [cap(a)-out,cap(a)];
  case 'archive-provenance': return [cap(b),other-out];
  default: throw Error(slug);
  }
}

function costAdviceLabels(slug,models,workloads) {
  const names=workloads.map(([input,output])=>models.find(m=>output<=m.output && input+output<=m.context).label);
  if(slug==='contract-cards'||slug==='incident-reports')return names;
  if(slug==='policy-extract')return [names[1]];
  return [names[0]];
}

function capacityAdviceLabels(slug,[a,b]) {
  switch(slug) {
  case 'reviewer-annotations':return [b.label,b.label,a.label];
  case 'release-diagnostics':return [b.label,b.label,a.label];
  case 'incident-timeline':case 'legal-clauses':case 'style-glossary':case 'migration-diffs':case 'contract-retrieval':
  case 'ticket-history':case 'long-form-storyboard':case 'validation-notes':return [a.label];
  default:return [];
  }
}

function verifyModel(record,fact) {
  const slug=record.id.slice('site-b-'.length);
  const group={'context-output':'context','workload-costs':'cost','tools-formats':'tools','batch-cache':'batch'}[record.hubId];
  const [,scenario,keys,...plan]=cases[group].find(c=>c[0]===slug);
  const expectedTitle={
    context:'What fits in one request for '+scenario+'?',cost:'What do '+scenario+' cost?',
    tools:'Which models support '+scenario+'?',batch:'What changes for '+scenario+'?'
  }[group];
  assert.equal(record.title,expectedTitle,'Scenario question');
  assert.equal(record.question,expectedTitle,'Scenario question');
  assert.equal(record.description,expectedTitle,'Scenario description');
  const models=[...keys].map(k=>{
    const id=ids[k];
    const limit=fact('claude-limits',id);
    assert.equal(fact('claude-versions',id).state,'active');
    assert.equal(limit.api,'Claude Messages API');
    return {id,label:aliases.get(id),context:limit.contextTokens,output:limit.outputTokens};
  });
  const table=record.sections[0].table;
  const rows=table.rows;
  prose.verifyLimits(group,record.limitations);
  const refs=()=>models.map(m=>{
    const p=fact('claude-pricing',m.id);
    assert(p.currency==='USD'&&p.rateUnitTokens===1000000,'USD per million token tariff');
    return {...m,...p,context:m.context,output:m.output,out:p.output};
  });
  switch(group){
  case 'context': {
    const [payload,service,initial,alternate,note]=plan;
    const input=payload+service, output=[initial,alternate];
    const overflow=fact('claude-context','context-window-overflow-behavior');
    assert.equal(overflow.combinedOverflow,'generation can stop before max_tokens');
    const verdict=models.map(m=>output.map(n=>n<=Math.min(m.context-input,m.output)));
    const expected=models.map((m,i)=>[m.id,m.context,m.output,m.context-input-initial,m.output-initial,...verdict[i].map(ok=>ok?'fits':'exceeds')].map(String));
    assert.deepEqual(rows,expected,'Capacity margins and eligibility');
    assert.deepEqual(table.columns,['Model ID','Context (tokens)','Output cap (tokens)','Initial context margin (tokens)',
      'Initial output margin (tokens)','Initial answer','Changed answer'],'Capacity scenario columns');
    display.verifyCapacityAnswer(record.answer,input,output,models,verdict);
    assert.equal(record.sections[0].text,note+' The request uses '+payload+' payload tokens and '+service+' instruction and service tokens.');
    prose.verifyAdvice(group,slug,record.sections[1].text,capacityEvidence(slug,models,input,initial,alternate),capacityAdviceLabels(slug,models));
    return {question:record.question,rule:'Both limits apply. Effective output is the smaller of the output cap and context remaining after input.',
      input, output, verdict, rows:expected, explanation:record.sections[1].text};
  }
  case 'cost': {
    const [a,b,note]=plan;
    const pricing=refs(), totals=[], expected=[];
    for(const [i,[input,output,count]] of [a,b].entries()){
      totals[i]=[];
      for(const m of pricing){
        const ok=input+output<=m.context&&output<=m.output;
        const charges=[projected(input*count,m.input),projected(output*count,m.out)];
        const total=charges[0]+charges[1];
        assert(Number.isSafeInteger(total));
        totals[i].push(ok?rounded(total):null);
        expected.push([['A','B'][i],m.id,count,input,output,m.input,m.out,
          ...(ok?[...charges,total].map(rounded):['n/a','n/a','n/a'])].map(String));
      }
    }
    assert.deepEqual(rows,expected,'USD components and eligibility');
    assert.deepEqual(table.columns,['Case','Model ID','Requests','Input per request (tokens)','Output per request (tokens)',
      'Input (USD / million tokens)','Output (USD / million tokens)','Input total (USD)','Output total (USD)','Total (USD)'],'Pricing units and column order');
    display.verifyCostAnswer(record.answer,models,totals);
    prose.verifyCostNotes(note,record.sections[0].text);
    prose.verifyAdvice(group,slug,record.sections[1].text,budgetEvidence(slug,pricing,a,b),costAdviceLabels(slug,pricing,[a,b]));
    return {question:record.question,rule:'Compare output and total capacity first. Multiply billed tokens by each USD rate, sum exact charges, then round half up to cents.',
      workloads:[a,b], totals, rows:expected, explanation:record.sections[1].text};
  }
  case 'tools': {
    const [kind,a,b,note]=plan;
    const condition=(m,x)=>{
      const structured=()=>fact('claude-structured','feature-compatibility');
      const limits=()=>fact('claude-structured','json-schema-limitations');
      const pdf=()=>fact('claude-pdf','check-pdf-requirements');
      switch(kind){
      case 'strict': return x===1&&structured().strictToolPlusJSON;
      case 'citations': return x===0||structured().jsonPlusCitations;
      case 'prefill': return x===0||structured().jsonPlusPrefill;
      case 'pdf': return x<=(m.context<1000000?pdf().pagesBelow1MTokens:pdf().pagesAt1MTokens);
      case 'pdfsize': return x<=pdf().requestMB;
      case 'program': return x===0||fact('claude-programmatic',m.id).programmatic;
      case 'stream': return x===0||structured().streaming;
      case 'structuredBatch': return x===0||structured().batch;
      case 'union': return x<=limits().unionParameterLimit;
      case 'strictCount': return x<=limits().strictToolsPerRequest;
      case 'batchStream': return x===0||fact('claude-batch','batch-limitations').stream;
      default: throw Error(kind);
      }
    };
    const verdict=models.map(m=>[condition(m,a),condition(m,b)]);
    if(kind==='batchStream'){
      assert.deepEqual([a,b],[1,0]);
      assert(verdict.every(([stream,file])=>!stream&&file),'Batch cannot deliver partial output in either scenario');
    }
    display.verifyToolTable(table,kind,[a,b],models,verdict);
    display.verifyToolAnswer(record.answer,kind,[a,b],models,verdict);
    assert.equal(record.sections[0].text,note,'Implementation recommendation');
    return {question:record.question,rule:kind,scenarios:[a,b],verdict,rows};
  }
  case 'batch': {
    const [kind,a,b,note]=plan;
    const batch=()=>fact('claude-batch','batch-limitations');
    const cache=()=>fact('claude-cache','cache-limitations');
    const variants=['stack','reuse','reuseLong'].includes(kind)?refs():models;
    const calculate=(m,x)=>{
      switch(kind){
      case 'deadline':return {eligible:batch().hours<=x,hours:batch().hours};
      case 'minimum':{
        const bound=fact('claude-cache',m.id).minimumPrefixTokens;
        return {eligible:bound<=x,minimum:bound};
      }
      case 'ttl':{
        const remains=cache().ttlMinutes.filter(ttl=>ttl>x);
        if(remains.length===1)return {windows:'one',minutes:remains[0]};
        return {windows:remains.length===0?'none':'both'};
      }
      case 'reuse':
      case 'reuseLong':{
        const write=kind==='reuseLong'?m.cacheWrite60:m.cacheWrite5;
        const cached=10000*(rate100(write)+(x-1)*rate100(m.cacheRead));
        return {cached:String(cached*10),ordinary:String(projected(x*10000,m.input)*10)};
      }
      case 'rows':
      case 'megabytes':{
        const limit=kind==='rows'?batch().requestCount:batch().maxMB;
        const count=1+Math.floor((x-1)/limit);
        return {files:count,limit:kind==='rows'?'request count':'size'};
      }
      case 'stack':{
        assert.equal(fact('claude-batch','using-prompt-caching-with-message-batches').stack,true);
        const hit=x>=fact('claude-cache',m.id).minimumPrefixTokens;
        return {ordinary:String(projected(x,m.input)*10),batch:String(projected(x,m.batchInput)*10),
          hit:hit?String(projected(x,m.cacheRead)*Math.round(batch().discountFactor*10)):null};
      }
      case 'prewarm':return {eligible:batch().minMaxTokens<=x};
      case 'concurrency':
        assert.equal(cache().firstResponseStarts,true);
        return {readPossible:x===1};
      default:throw Error(kind);
      }
    };
    const decisions=variants.map(m=>[calculate(m,a),calculate(m,b)]);
    display.verifyBatchTable(table,kind,[a,b],models,decisions);
    display.verifyBatchAnswer(record.answer,kind,[a,b],models,decisions);
    prose.verifyBatchNotes(kind,note,record.sections[0].text);
    return {question:record.question,rule:kind,scenarios:[a,b],decisions,rows,explanation:record.sections[0].text};
  }
  default: throw Error(record.hubId);
  }
}
module.exports={verifyModel};
