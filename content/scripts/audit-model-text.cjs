const assert=require('node:assert/strict');

// This module reads the claims in the finished article. It never renders a
// reference answer and has no dependency on the writer or its wording helpers.
function read(pattern,text,context) {
  const fields=pattern.exec(text);
  assert(fields,context+' — unrecognized claim: '+text);
  return fields;
}

function same(actual,expected,context) {
  assert.deepEqual(actual,expected,context);
}

function modelSet(list,roster,context) {
  const aliases=list.split(/,\s*|\s+and\s+|\s+or\s+/);
  const selected=aliases.map(alias=>{
    const match=roster.find(m=>m.label===alias);
    assert(match,context+' — unknown model '+alias);
    return match.id;
  });
  assert(new Set(selected).size===selected.length,context+' — repeated model');
  return selected.sort();
}

function expectedSet(roster,verdict,option) {
  return roster.filter((_,index)=>verdict[index][option]).map(m=>m.id).sort();
}

function modelOwner(alias,roster,context) {
  const match=roster.find(m=>m.label===alias);
  assert(match,context+' — expected one model as the owner of this result: '+alias);
  return match.id;
}

function verifyCapacityAnswer(text,input,caps,roster,verdict) {
  const context='Capacity verdict in the answer';
  const [,body,initial,changed]=read(/^With (\d+) input tokens, (.+)\. Under the changed reservation, (.+)\.$/,text,context);
  same(Number(body),input,context+' — input tokens');
  [initial,changed].forEach((claim,option)=>{
    const [,quantity,judgment,models]=read(/^(\d+) output tokens (fit on (.+)|exceed a limit on both models)$/,claim,context);
    same(Number(quantity),caps[option],context+' — output tokens in scenario '+(option+1));
    same(judgment.startsWith('fit on ')?modelSet(models,roster,context):[],
      expectedSet(roster,verdict,option),context+' — feasible models in scenario '+(option+1));
  });
}

function verifyCostAnswer(text,roster,totals) {
  const context='USD totals in the answer';
  const [,first,second]=read(/^Workload A — (.+)\. Workload B — (.+)\.$/,text,context);
  [first,second].forEach((sentence,i)=>{
    const entries=new Map();
    for(const clause of sentence.split('; ')){
      const [,alias,amount]=read(/^(.+?) (?:costs \$(\d+\.\d{2})|exceeds a token limit)$/,clause,context);
      const model=modelOwner(alias,roster,context);
      assert(!entries.has(model),context+' — duplicate model in a workload');
      entries.set(model,amount??null);
    }
    const scope=context+' — workload '+['A','B'][i];
    same(entries.size,roster.length,scope+' count');
    roster.forEach((m,j)=>{
      assert(entries.has(m.id),scope+' missing '+m.label);
      same(entries.get(m.id),totals[i][j],scope+' amount or feasibility for '+m.label);
    });
  });
}

// Independent interpretation of each enumerated condition. Numerical labels
// have a quantity and an explicit unit, which are read separately.
const toolConditions={
  strict:new Map([['Strict tool alone',0],['Strict tool and final JSON',1]]),
  citations:new Map([['Citations off',0],['Citations on',1]]),
  prefill:new Map([['Prefill off',0],['Prefill on',1]]),
  program:new Map([['Ordinary client dispatch',0],['Programmatic calls',1]]),
  stream:new Map([['Synchronous without streaming',0],['Synchronous with streaming',1]]),
  structuredBatch:new Map([['Synchronous request',0],['Message Batch',1]]),
  batchStream:new Map([['Batch with streaming off',0],['Batch with streaming on',1]])
};
const units={
  pdf:['PDF page','PDF pages'],pdfsize:['MB','MB'],union:['union-type parameter','union-type parameters'],
  strictCount:['strict tool','strict tools'],
  deadline:['hour','hours'],minimum:['prefix token','prefix tokens'],ttl:['minute since the eligible use','minutes since the eligible use'],
  reuse:['request','requests'],reuseLong:['request','requests'],rows:['message request','message requests'],
  megabytes:['MB','MB'],stack:['billed prefix token','billed prefix tokens'],prewarm:['output token','output tokens']
};
const timing=new Map([['Before the first response starts',0],['After the first response starts',1]]);

function conditionValue(kind,label) {
  const dictionary=toolConditions[kind]||(kind==='concurrency'?timing:null);
  const context='Scenario label for '+kind;
  if(dictionary){
    assert(dictionary.has(label),context+' — unknown option '+label);
    return dictionary.get(label);
  }
  const [,amount,unit]=read(/^(\d+) (.+)$/,label,context);
  const count=Number(amount);
  same(unit,units[kind][count===1?0:1],context+' — unit or grammatical number');
  return count;
}

function checkColumns(columns,kind,options) {
  same(columns[0],'Model ID','First table column must identify the model');
  same(columns.length,3,'Expected two scenario columns');
  same(columns.slice(1).map(label=>conditionValue(kind,label)),options,'Scenario columns in the table');
}

const toolQualifier={
  strict:/^A strict tool alone validates its arguments\. A final structured response also needs its own schema\.$/,
  citations:/^Native citation blocks conflict with the JSON response constraint\.$/,
  prefill:/^The JSON output mode does not accept an assistant prefill\.$/,
  pdf:/^The page limit depends on the model’s context class\.$/,
  pdfsize:/^The first-party ceiling applies to the complete request\.$/,
  program:/^The ordinary mode dispatches in the client application\. Calling a client tool from inside a program requires model support and code_execution_20260120 or a later tool version\.$/,
  stream:/^Synchronous streaming can deliver partial data\. With streaming disabled, the caller receives the completed response and no partial chunks\.$/,
  structuredBatch:/^A structured response schema is compatible with Message Batches\. A synchronous fallback returns directly and bypasses the asynchronous batch job\.$/,
  union:/^The ceiling applies across strict schemas in the same request\.$/,
  strictCount:/^The cap applies to strict tools in one request\. Grammar complexity may impose additional limits\.$/
};

function verifyToolAnswer(text,kind,options,roster,verdict) {
  const context='API compatibility conclusion in the answer';
  if(kind==='batchStream'){
    const [,models,exception]=read(/^Message Batches cannot stream partial output on either (.+?)\. (.+)$/,text,context+' — streaming is unavailable');
    same(modelSet(models,roster,context),roster.map(m=>m.id).sort(),context+' — streaming model scope');
    read(/^Turning streaming off permits file delivery after batch processing\. It never provides partial output as the request runs\.$/,
      exception,context+' — changed option is final-file delivery only');
    return;
  }
  const [,first,original,second,changed,qualification]=read(
    /^Original condition \(([^()]+)\): (.+?)\. Changed condition \(([^()]+)\): (.+?)\. (.+)$/,text,context);
  same([first,second].map(label=>conditionValue(kind,label)),options,context+' — options');
  [original,changed].forEach((claim,i)=>{
    const listed=claim==='Neither model supports this configuration'?[]:
      modelSet(read(/^(.+) supports? this configuration$/,claim,context)[1],roster,context);
    same(listed,expectedSet(roster,verdict,i),context+' — supported models in scenario '+(i+1));
  });
  read(toolQualifier[kind],qualification,context+' — feature qualification');
}

function readToolCell(kind,cell) {
  if(kind==='batchStream'){
    if(cell==='Streaming request rejected') return false;
    same(cell,'Accepted as file only; no partial output','Batch file-only table outcome');
    return true;
  }
  if(cell==='Does not meet condition')return false;
  same(cell,'Meets condition','API compatibility table verdict');
  return true;
}

function verifyToolTable(table,kind,options,roster,verdict) {
  checkColumns(table.columns,kind,options);
  same(table.rows.map(row=>row[0]),roster.map(m=>m.id),'Model IDs in the API compatibility table');
  table.rows.forEach((row,i)=>same(row.slice(1).map(cell=>readToolCell(kind,cell)),verdict[i],'API compatibility table for '+row[0]));
}

// Convert USD with up to nine decimal places to an exact integer for
// comparison. The audit calculates its own amounts in those decimal units.
function nanos(amount) {
  const [,whole,fraction]=read(/^(\d+)\.(\d{2,9})$/,amount,'Exact decimal USD');
  return (BigInt(whole)*1000000000n+BigInt(fraction.padEnd(9,'0'))).toString();
}

function readBatchOutcome(kind,text) {
  const context='Batch or cache outcome for '+kind;
  switch(kind){
  case 'deadline': {
    const [,verdict,hours]=read(/^(Covers|Shorter than) the (\d+)-hour expiry window$/,text,context);
    return {eligible:verdict==='Covers',hours:Number(hours)};
  }
  case 'minimum': {
    const [,verdict,bound]=read(/^(Eligible at|Below the) (\d+)-token minimum$/,text,context);
    return {eligible:verdict==='Eligible at',minimum:Number(bound)};
  }
  case 'ttl':
    if(text==='Both retention windows expire')return {windows:'none'};
    if(text==='Both retention windows cover this interval')return {windows:'both'};
    return {windows:'one',minutes:Number(read(/^Only the (\d+)-minute retention window covers this interval$/,text,context)[1])};
  case 'reuse':
  case 'reuseLong': {
    const [,cached,ordinary]=read(/^\$(\d+\.\d+) cached versus \$(\d+\.\d+) regular input$/,text,context);
    return {cached:nanos(cached),ordinary:nanos(ordinary)};
  }
  case 'rows':
  case 'megabytes': {
    const [,count,noun,limit]=read(/^At least (\d+) (file|files) by (request count|size)$/,text,context);
    same(noun,Number(count)===1?'file':'files',context+' — file count agreement');
    return {files:Number(count),limit};
  }
  case 'stack': {
    const [,ordinary,batch,hit]=read(/^\$(\d+\.\d+) standard \/ \$(\d+\.\d+) batch \/ (.+)$/,text,context);
    return {ordinary:nanos(ordinary),batch:nanos(batch),
      hit:hit==='cache read ineligible'?null:nanos(read(/^\$(\d+\.\d+) batch cache read if hit$/,hit,context)[1])};
  }
  case 'prewarm':
    if(text==='Rejected in batch')return {eligible:false};
    same(text,'Meets batch output minimum',context);
    return {eligible:true};
  case 'concurrency':
    if(text==='Cache availability not established')return {readPossible:false};
    same(text,'Cache entry may be read',context);
    return {readPossible:true};
  default:throw Error(kind);
  }
}

// Dots inside aliases and monetary amounts are data. Split only at the
// explicit marker between the two scenarios.
function verifyBatchAnswer(text,kind,options,roster,results) {
  const context='Batch or cache conclusion in the answer';
  const [,first,original,second,changed]=read(
    /^Original condition \(([^()]+)\): (.+)\. Changed condition \(([^()]+)\): (.+)\.$/,text,context);
  same([first,second].map(label=>conditionValue(kind,label)),options,context+' — options or units');
  [original,changed].forEach((claim,i)=>{
    const byModel=new Map();
    for(const clause of claim.split('; ')){
      const [,alias,data]=read(/^(.+?) — (.+)$/,clause,context);
      const id=modelOwner(alias,roster,context);
      assert(!byModel.has(id),context+' — repeated model');
      byModel.set(id,readBatchOutcome(kind,data));
    }
    same(byModel.size,roster.length,context+' — scope');
    roster.forEach((m,j)=>same(byModel.get(m.id),results[j][i],context+' — scenario '+(i+1)+' for '+m.label));
  });
}

function verifyBatchTable(table,kind,options,roster,results) {
  checkColumns(table.columns,kind,options);
  same(table.rows.map(row=>row[0]),roster.map(m=>m.id),'Model IDs in the batch table');
  table.rows.forEach((row,i)=>{
    same(row.slice(1).map(cell=>readBatchOutcome(kind,cell)),results[i],'Batch or cache table for '+row[0]);
  });
}

module.exports={
  verifyCapacityAnswer,verifyCostAnswer,verifyToolAnswer,verifyToolTable,verifyBatchAnswer,verifyBatchTable
};
