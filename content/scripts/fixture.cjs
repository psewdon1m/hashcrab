const {fs,assert,section,table,source,article,from,write,decimal,sealReview}=require('./common.cjs');
const out=process.argv[2];
if(!out) throw new Error('Usage: node content/scripts/fixture.cjs OUTPUT');
const tasks=[
  ['median-latency','Middle latency in a sorted local sample',[10,25,80],x=>x.toSorted((a,b)=>a-b)[1],
    'Sort the three latency readings and select the middle value. The slow tail is outside this statistic.'],
  ['latency-span','Latency span across a local sample',[12,42,93],x=>Math.max(...x)-Math.min(...x),
    'Subtract the fastest reading from the slowest to show the range. The range does not locate a typical request.'],
  ['end-to-end','End-to-end time from sequential local steps',[8,11,20],x=>x[0]+x[1]+x[2],
    'The three steps run serially, so add their durations. Concurrent stages would require a different estimate.'],
  ['parallel-time','Completion time for parallel local tasks',[80,95,53],x=>Math.max(...x),
    'The stage ends when its slowest task finishes. Summing tasks would answer a different question.'],
  ['fixed-overhead','Local task time after removing setup',[160,30,0],x=>x[0]-x[1],
    'Subtract a separately measured setup duration from wall-clock time. This assumes the steps do not overlap.'],
  ['tail-bound','Difference above a local benchmark target',[114,100,60],x=>x[0]-x[1],
    'Compare the sample maximum with the stated target. This difference does not estimate an exceedance probability.']
];
const facts=Object.fromEntries(tasks.map(([id,,values])=>[id,{values,unit:'ms',data:'synthetic'}]));
const src=source({id:'fixture-latency',publisher:'HashCrab test data',title:'Synthetic latency worksheet',
  url:'https://web.hashcrab.example/methodology/',version:'fixture.v1',terms:'Project test fixture',
  termsUrl:'https://web.hashcrab.example/methodology/',attribution:'Artificial data for local tests.',
  retrievedAt:'2026-12-16T00:00:00Z',facts});
const records=tasks.map(([slug,title,values,calc,method])=>{
  const result=calc(values);
  assert.equal(typeof result,'number');
  const draft=article({site:'site-a',hub:'forms-dialogs',slug:'fixture-'+slug,title,answer:'Synthetic result: '+decimal(result,0)+' ms.',
    sections:[section('calculation','Local calculation',method,table('Synthetic worksheet',['Input','Duration (ms)'],values.map((v,i)=>[i+1,v])))],
    limitations:'All input values were created for a rendering test. They do not represent observed traffic.',
    refs:[from(src.sourceId,slug)],review:'Checked fixture worksheet and expected result: '+result+' ms.'});
  return sealReview(draft,[src],draft.review.result);
});
write(out,'sources.json',[src]);
write(out,'records.json',records);
