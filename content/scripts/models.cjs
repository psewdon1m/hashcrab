const {fs,path,assert,from,section,table,article,source,snapshot} = require('./common.cjs');
const cases = require('./model-cases.cjs');
const {costDecision,contextDecision}=require('./model-analysis.cjs');

const variants = {
  H:{id:'claude-haiku-4-5-20251001', label:'Haiku 4.5', context:200000, output:64000, input:1, out:5, cacheRate:0.1, cacheMin:4096, pdf:100, programmatic:false},
  S:{id:'claude-sonnet-4-6', label:'Sonnet 4.6', context:1000000, output:128000, input:3, out:15, cacheRate:0.3, cacheMin:1024, pdf:600, programmatic:true},
  O:{id:'claude-opus-4-8', label:'Opus 4.8', context:1000000, output:128000, input:5, out:25, cacheRate:0.5, cacheMin:1024, pdf:600, programmatic:true},
  N:{id:'claude-sonnet-5-5', label:'Sonnet 5.5', context:1000000, output:128000, input:2, out:10, cacheRate:0.1, cacheMin:512, pdf:600, programmatic:true},
};
const root='https://platform.claude.com/docs/en/';
const each=fn=>Object.fromEntries(Object.values(variants).map(m=>[m.id,fn(m)]));
const unit=1000000;
function modelFacts(directory) {
  const build=(id, relative, title, facts, verify)=>{
    const inputPath=path.join(directory,relative.split('/').at(-1)+'.md');
    const raw=fs.readFileSync(inputPath);
    verify(raw.toString().replace(/\u00a0/g,' '));
    return source({id,publisher:'Anthropic',title,url:root+relative,version:snapshot.slice(0,10),
      terms:'Normalized facts only. No provider prose or code is redistributed.',
      termsUrl:'https://www.anthropic.com/legal/commercial-terms',attribution:'Anthropic, Claude Platform documentation.',raw,facts,
      retrievedAt:fs.statSync(inputPath).mtime.toISOString()});
  };
  const all=(text,parts)=>parts.forEach(part=>assert(text.includes(part),part));
  return [
    build('claude-limits','models/overview','Claude models and limits',each(m=>({contextTokens:m.context, outputTokens:m.output, api:'Claude Messages API'})),
      text=>Object.values(variants).forEach(m=>assert(text.split('\n').some(l=>l.includes(m.label)&&l.includes(m.context===200000?'200K tokens':'1M tokens')&&l.includes(m.output===64000?'64K tokens':'128K tokens')),m.label))),
    build('claude-versions','about-claude/model-deprecations','Claude API model lifecycle',each(()=>({state:'active',channel:'Anthropic-operated Claude API'})),
      text=>Object.values(variants).forEach(m=>assert(text.split('\n').some(l=>l.includes(m.id)&&l.includes('Active')),m.id))),
    build('claude-context','build-with-claude/context-windows','Claude context windows',
      {'context-window-overflow-behavior':{inputOnlyOverflow:'HTTP 400',combinedOverflow:'generation can stop before max_tokens',cachedInputCounts:true}},
      t=>all(t,['model_context_window_exceeded','Cached prompt prefixes still occupy'])),
    build('claude-pricing','about-claude/pricing','Claude API token rates',each(m=>({currency:'USD',rateUnitTokens:unit,input:m.input,output:m.out,
      cacheRead:m.cacheRate, cacheWrite5:m.input*1.25, cacheWrite60:m.input*2, batchInput:m.input/2,batchOutput:m.out/2})),
      text=>Object.values(variants).forEach(m=>{
        const rows=text.split('\n').filter(l=>l.startsWith('| Claude '+m.label+' |'));
        const rates=[m.input,m.input*1.25,m.input*2,m.cacheRate,m.out];
        assert(rows.some(l=>rates.every((r,i)=>Number(l.split('|')[i+2].trim().match(/^\$([0-9.]+)/)?.[1])===r)),m.label+' standard and cache price');
        assert(rows.some(l=>[m.input/2,m.out/2].every((r,i)=>Number(l.split('|')[i+2].trim().match(/^\$([0-9.]+)/)?.[1])===r)),m.label+' batch price');
      })),
    build('claude-structured','build-with-claude/structured-outputs','Structured outputs and strict tools',
      {'feature-compatibility':{strictToolPlusJSON:true,jsonPlusCitations:false,jsonPlusPrefill:false,streaming:true,batch:true},
        'json-schema-limitations':{unionParameterLimit:16,strictToolsPerRequest:20,countsAcrossStrictSchemas:true}},
      t=>all(t,['Prefilling is incompatible','Parameters with union types | 16','Strict tools per request | 20','in the same request','Citations'])),
    build('claude-programmatic','agents-and-tools/tool-use/programmatic-tool-calling','Programmatic tool calling eligibility',
      each(m=>({programmatic:m.programmatic,minimumToolVersion:'code_execution_20260120'})),
      t=>all(t,['doesn’t support programmatic tool calling','code_execution_20260120','Sonnet 4.6','Sonnet 5.5','Opus 4.8'])),
    build('claude-pdf','build-with-claude/pdf-support','Claude PDF request limits',
      {'check-pdf-requirements':{pagesBelow1MTokens:100,pagesAt1MTokens:600,requestMB:128}},
      t=>all(t,['600 (100 when','128 MB'])),
    build('claude-cache','build-with-claude/prompt-caching','Claude prompt caching conditions',
      {...each(m=>({minimumPrefixTokens:m.cacheMin})),'cache-limitations':{ttlMinutes:[5,60],prefixMatch:true,firstResponseStarts:true}},
      t=>all(t,['4,096 tokens','1,024 tokens','512 tokens','first response starts','Claude Sonnet 5.5'])),
    build('claude-batch','build-with-claude/batch-processing','Claude Message Batches constraints',
      {'batch-limitations':{hours:24,requestCount:100000,maxMB:256,stream:false,minMaxTokens:1,discountFactor:0.5},
        'using-prompt-caching-with-message-batches':{stack:true,hits:'best effort'}},
      t=>all(t,['100,000','256','24 hours','can stack']))
  ];
}

const {tokenCost,exactUSD,centsUSD}=require('./money.cjs');
const copy=require('./model-copy.cjs');

function toolRules(fact) {
  const structured=fact('claude-structured','feature-compatibility');
  const schema=fact('claude-structured','json-schema-limitations');
  const pdf=fact('claude-pdf','check-pdf-requirements');
  return {
    strict:[x=>x===1&&structured.strictToolPlusJSON,'claude-structured','feature-compatibility'],
    citations:[x=>x===0||structured.jsonPlusCitations,'claude-structured','feature-compatibility'],
    prefill:[x=>x===0||structured.jsonPlusPrefill,'claude-structured','feature-compatibility'],
    pdf:[(x,m)=>x<=(m.context>=1000000?pdf.pagesAt1MTokens:pdf.pagesBelow1MTokens),'claude-pdf','check-pdf-requirements'],
    pdfsize:[x=>x<=pdf.requestMB,'claude-pdf','check-pdf-requirements'],
    program:[(x,m)=>x===0||m.programmatic,'claude-programmatic',null],
    stream:[x=>x===0||structured.streaming,'claude-structured','feature-compatibility'],
    structuredBatch:[x=>x===0||structured.batch,'claude-structured','feature-compatibility'],
    union:[x=>x<=schema.unionParameterLimit,'claude-structured','json-schema-limitations'],
    strictCount:[x=>x<=schema.strictToolsPerRequest,'claude-structured','json-schema-limitations'],
    batchStream:[x=>x===0||fact('claude-batch','batch-limitations').stream,'claude-batch','batch-limitations']
  };
}
function evaluateBatch(m,type,x,batch,cache) {
  const files=(count,limit,unit)=>{
    const n=Math.ceil(count/limit);
    return 'At least '+n+' '+(n===1?'file':'files')+' by '+unit;
  };
  switch(type){
  case 'deadline': return (x>=batch.hours?'Covers':'Shorter than')+' the '+batch.hours+'-hour expiry window';
  case 'minimum': return (x>=m.cacheMin?'Eligible at ':'Below the ')+m.cacheMin+'-token minimum';
  case 'ttl': return x<cache.ttlMinutes[0]?'Both retention windows cover this interval':x<cache.ttlMinutes[1]?
    'Only the '+cache.ttlMinutes[1]+'-minute retention window covers this interval':'Both retention windows expire';
  case 'reuse':
  case 'reuseLong': {
    const first=tokenCost(10000,type==='reuseLong'?m.cacheWrite60:m.cacheWrite5);
    const later=tokenCost(10000*(x-1),m.cacheRate);
    return '$'+exactUSD(first+later)+' cached versus $'+exactUSD(tokenCost(10000*x,m.input))+' regular input';
  }
  case 'rows': return files(x,batch.requestCount,'request count');
  case 'megabytes': return files(x,batch.maxMB,'size');
  case 'stack': return '$'+exactUSD(tokenCost(x,m.input))+' standard / $'+exactUSD(tokenCost(x,m.batchInput))+' batch / '+
    (x<m.cacheMin?'cache read ineligible':'$'+exactUSD(tokenCost(x,m.cacheRate)*BigInt(batch.discountFactor*10),9)+' batch cache read if hit');
  case 'prewarm': return x<batch.minMaxTokens?'Rejected in batch':'Meets batch output minimum';
  case 'concurrency': return x===0?'Cache availability not established':'Cache entry may be read';
  default: throw new Error(type);
  }
}

function modelArticles(sources) {
  const result=[];
  const registry=new Map(sources.map(s=>[s.sourceId,s.facts]));
  const fact=(source,locator)=>registry.get(source)[locator];
  const constraints=fact('claude-batch','batch-limitations');
  const cacheConstraints=fact('claude-cache','cache-limitations');
  const rules=toolRules(fact);
  const pair=keys=>[...keys].map(k=>{
    const {id,label}=variants[k];
    const lim=fact('claude-limits',id), tariff=fact('claude-pricing',id);
    assert(tariff.currency==='USD'&&tariff.rateUnitTokens===unit);
    return {id,label,context:lim.contextTokens,output:lim.outputTokens,input:tariff.input,out:tariff.output,
      batchInput:tariff.batchInput,cacheRate:tariff.cacheRead,cacheWrite5:tariff.cacheWrite5,cacheWrite60:tariff.cacheWrite60,
      cacheMin:fact('claude-cache',id).minimumPrefixTokens,programmatic:fact('claude-programmatic',id).programmatic};
  });
  const fits=(m,i,o)=>o<=m.output && i<=m.context-o;
  function add(hub,slug,title,models,answer,sections,limitations,refs,review) {
    const base=models.flatMap(m=>[from('claude-limits',m.id),from('claude-versions',m.id)]);
    result.push(article({site:'site-b',hub,slug,title,answer,sections,refs:[...base,...refs],limitations,review,context:copy.scope}));
  }

  for(const [slug,name,keys,input,overhead,output,other,note] of cases.context){
    const models=pair(keys), used=input+overhead;
    const valid=models.map(m=>[fits(m,used,output),fits(m,used,other)]);
    const rows=models.map((m,i)=>[m.id,m.context,m.output,m.context-used-output,m.output-output,valid[i][0]?'fits':'exceeds',valid[i][1]?'fits':'exceeds']);
    const ceilings=models.map(m=>Math.min(m.context-used,m.output));
    const answer=copy.contextAnswer(used,[output,other],models.map(m=>m.label),valid);
    add('context-output',slug,'What fits in one request for '+name+'?',models,answer,
      [section('reservation','Token reservations',note+' The request uses '+input+' payload tokens and '+overhead+' instruction and service tokens.',
        table('Synchronous single-request budget',['Model ID','Context (tokens)','Output cap (tokens)','Initial context margin (tokens)','Initial output margin (tokens)','Initial answer','Changed answer'],rows)),
        section('choice','What determines feasibility',contextDecision(slug,models,used,output,other,ceilings))],
      copy.caveats.context,[from('claude-context','context-window-overflow-behavior')],'Compare each reservation with the two token ceilings.');
  }
  for(const [slug,name,keys,a,b,note] of cases.cost){
    const models=pair(keys), rows=[], totals=[[],[]];
    for(const [i,w] of [a,b].entries()){
      for(const m of models){
        const input=tokenCost(w[0]*w[2],m.input), output=tokenCost(w[1]*w[2],m.out);
        const ok=fits(m,w[0],w[1]);
        totals[i].push(ok?centsUSD(input+output):null);
        rows.push([['A','B'][i],m.id,w[2],w[0],w[1],m.input,m.out,ok?centsUSD(input):'n/a',ok?centsUSD(output):'n/a',ok?centsUSD(input+output):'n/a']);
      }
    }
    const answer=copy.costAnswer(models.map(m=>m.label),totals);
    add('workload-costs',slug,'What do '+name+' cost?',models,answer,
      [section('projection','Two workloads',copy.projection(note),
        table('Standard projected token charges',['Case','Model ID','Requests','Input per request (tokens)','Output per request (tokens)','Input (USD / million tokens)','Output (USD / million tokens)','Input total (USD)','Output total (USD)','Total (USD)'],rows)),
        section('choice','Budget decision',costDecision(slug,models,a,b,fits))],
      copy.caveats.cost,models.map(m=>from('claude-pricing',m.id)),'Check decimal rates, feasible workloads, rounded totals and exact charges.');
  }
  for(const [slug,name,keys,type,a,b,note] of cases.tools){
    const models=pair(keys);
    const [check,sourceId,locator]=rules[type];
    const valid=models.map(m=>[check(a,m),check(b,m)]);
    const rows=models.map((m,i)=>[m.id,copy.resultCell(type,a,valid[i][0]),copy.resultCell(type,b,valid[i][1])]);
    const refs=locator?[from(sourceId,locator)]:models.map(m=>from(sourceId,m.id));
    add('tools-formats',slug,'Which models support '+name+'?',models,copy.toolAnswer(type,[a,b],models.map(m=>m.label),valid),
      [section('decision','Implementation decision',note,table(copy.kinds[type][0],['Model ID',copy.toolLabel(type,a),copy.toolLabel(type,b)],rows))],
      copy.caveats.tools,refs,'Check the original requirement and the changed condition against the API rule.');
  }
  for(const [slug,name,keys,type,a,b,note] of cases.batch){
    const models=pair(keys);
    const cache=['minimum','ttl','reuse','reuseLong','stack','concurrency'].includes(type);
    const batch=['deadline','rows','megabytes','stack','prewarm'].includes(type);
    const prices=['reuse','reuseLong','stack'].includes(type);
    const values=models.map(m=>[a,b].map(x=>evaluateBatch(m,type,x,constraints,cacheConstraints)));
    const rows=models.map((m,i)=>[m.id,...values[i]]);
    const refs=[...(prices?models.map(m=>from('claude-pricing',m.id)):[]),
      ...(cache?[from('claude-cache','cache-limitations')]:[]),
      ...(['minimum','stack'].includes(type)?models.map(m=>from('claude-cache',m.id)):[]),
      ...(batch?[from('claude-batch','batch-limitations')]:[]),
      ...(type==='stack'?[from('claude-batch','using-prompt-caching-with-message-batches')]:[])];
    add('batch-cache',slug,'What changes for '+name+'?',models,copy.batchAnswer(type,[a,b],models.map(m=>m.label),values),
      [section('baseline','Conditions and baseline',note+' '+copy.batchGuidance[type],
        table(copy.batchLabels[type][0],['Model ID',copy.batchLabel(type,a),copy.batchLabel(type,b)],rows))],
      copy.caveats.batch,refs,'Check each outcome against the published batch, retention or billing rule.');
  }
  return result;
}
module.exports={modelFacts,modelArticles};
