const scope='Anthropic-operated Claude Messages API. Standard USD pricing without regional modifiers or negotiated rates.';
const caveats={
  context:'Capacity is calculated, including any generated thinking tokens in the output budget. If the API accepts a reservation larger than the remaining context, generation can still stop at the context limit.',
  cost:'These are hypothetical volumes. The same token counts are assumed for each model, although model tokenizers can differ. The estimate excludes additional tools, taxes, rebates and cache rates.',
  tools:'The result covers the documented combination or cap in the Claude Messages API. Account limits, input validation and the model response still need separate checks.',
  batch:'Pricing covers the listed components only. Exact matching and cache availability affect estimated reads. Actual account access and job completion depend on the live service.'
};
const kinds={
  strict:['strict arguments and final JSON schema',['Strict tool alone','Strict tool and final JSON'],'A strict tool alone validates its arguments. A final structured response also needs its own schema.'],
  citations:['native citations and constrained JSON',['Citations off','Citations on'],'Native citation blocks conflict with the JSON response constraint.'],
  prefill:['assistant prefill and structured JSON',['Prefill off','Prefill on'],'The JSON output mode does not accept an assistant prefill.'],
  pdf:['PDF pages per request',null,'The page limit depends on the model’s context class.','PDF pages'],
  pdfsize:['PDF request size',null,'The first-party ceiling applies to the complete request.','MB'],
  program:['tool dispatch method',['Ordinary client dispatch','Programmatic calls'],'The ordinary mode dispatches in the client application. Calling a client tool from inside a program requires model support and code_execution_20260120 or a later tool version.'],
  stream:['structured outputs',['Synchronous without streaming','Synchronous with streaming'],'Synchronous streaming can deliver partial data. With streaming disabled, the caller receives the completed response and no partial chunks.'],
  structuredBatch:['structured outputs',['Synchronous request','Message Batch'],'A structured response schema is compatible with Message Batches. A synchronous fallback returns directly and bypasses the asynchronous batch job.'],
  union:['parameters using union types',null,'The ceiling applies across strict schemas in the same request.','union-type parameters'],
  strictCount:['number of strict tool definitions',null,'The cap applies to strict tools in one request. Grammar complexity may impose additional limits.','strict tools'],
  batchStream:['Message Batch result delivery',['Batch with streaming off','Batch with streaming on'],'Turning streaming off permits file delivery after batch processing. It never provides partial output as the request runs.']
};
const batchLabels={
  deadline:['Deadline (hours)','hours'],minimum:['Prefix length (tokens)','prefix tokens'],
  ttl:['Time since eligible use (minutes)','minutes since the eligible use'],reuse:['Requests','requests'],
  reuseLong:['Requests','requests'],rows:['Message requests','message requests'],megabytes:['Encoded body size (MB)','MB'],
  stack:['Shared prefix (billed tokens)','billed prefix tokens'],prewarm:['max_tokens (tokens)','output tokens'],
  concurrency:['Timing of first response',null]
};
const batchGuidance={
  deadline:'The expiry time is a processing bound. It does not guarantee a successful response by the deadline.',
  minimum:'The no-cache case bills the full input at standard rates. A short prefix is processed without caching.',
  ttl:'Without caching, each use is billed at ordinary input rates. After expiry, another creation can be needed.',
  reuse:'For a shared 10,000-token prefix, compare one five-minute write plus later eligible reads against regular input on every request.',
  reuseLong:'For 10,000 shared tokens, compare the one-hour write and later matching reads with billing every request at the standard input rate.',
  rows:'Apply the request ceiling to each batch. Body size and account queue limits can impose a lower usable ceiling.',
  megabytes:'Apply the encoded body-size ceiling to the entire batch and check the request-count bound separately.',
  stack:'Compare standard input, uncached batch input and a conditional batch cache read. Creation and output charges remain separate. Displayed USD values retain their exact decimal precision.',
  prewarm:'An eligible synchronous cache pre-warm may use zero. A batched request requires a positive response cap.',
  concurrency:'Without a cache hit, repeated input is billed at the standard rate. Use actual usage fields to confirm that a read occurred.'
};
const projection=note=>note+' Each component uses tokens per request × request count × rate per million tokens ÷ 1,000,000. The table and workload totals round half up to cents after adding the exact components. The budget example retains exact USD decimals.';
const labels={H:'Haiku 4.5',S:'Sonnet 4.6',O:'Opus 4.8',N:'Sonnet 5.5'};
function contextAnswer(input,outputs,models,valid) {
  const result=outputs.map((n,i)=>{
    const names=models.filter((_,j)=>valid[j][i]);
    return n+' output tokens '+(names.length?'fit on '+names.join(' and '):'exceed a limit on both models');
  });
  return 'With '+input+' input tokens, '+result[0]+'. Under the changed reservation, '+result[1]+'.';
}
function costAnswer(models,totals) {
  return totals.map((list,i)=>'Workload '+['A','B'][i]+' — '+list.map((cost,j)=>models[j]+
    (cost===null?' exceeds a token limit':' costs $'+cost)).join('; ')).join('. ')+'.';
}
function toolLabel(kind,value) {
  const [,labelsByValue,,unit]=kinds[kind];
  return labelsByValue?.[value]||quantity(value,unit);
}
function toolAnswer(kind,options,models,valid) {
  if(kind==='batchStream'){
    return 'Message Batches cannot stream partial output on either '+models.join(' or ')+'. '+kinds[kind][2];
  }
  const cases=options.map((option,i)=>{
    const names=models.filter((_,j)=>valid[j][i]);
    return ['Original condition','Changed condition'][i]+' ('+toolLabel(kind,option)+'): '+
      (names.length?names.join(' and ')+' '+(names.length===1?'supports':'support')+' this configuration.':'Neither model supports this configuration.');
  });
  return cases.join(' ')+' '+kinds[kind][2];
}
function resultCell(kind,option,allowed) {
  if (kind==='batchStream') return option===0?'Accepted as file only; no partial output':'Streaming request rejected';
  return allowed?'Meets condition':'Does not meet condition';
}
function batchLabel(kind,value) {
  if(kind==='concurrency') return value?'After the first response starts':'Before the first response starts';
  return quantity(value,batchLabels[kind][1]);
}
const singular={
  'PDF pages':'PDF page','union-type parameters':'union-type parameter','strict tools':'strict tool',
  hours:'hour','prefix tokens':'prefix token','minutes since the eligible use':'minute since the eligible use',
  requests:'request','message requests':'message request','billed prefix tokens':'billed prefix token','output tokens':'output token'
};
function quantity(value,unit) {
  return value+' '+(value===1?(singular[unit]??unit):unit);
}
function batchAnswer(kind,options,models,values) {
  return options.map((v,i)=>['Original condition','Changed condition'][i]+' ('+batchLabel(kind,v)+'): '+
    models.map((label,j)=>label+' — '+values[j][i]).join('; ')+'.').join(' ');
}
module.exports={scope,caveats,kinds,batchLabels,batchGuidance,projection,labels,contextAnswer,costAnswer,toolLabel,toolAnswer,resultCell,batchLabel,batchAnswer};
