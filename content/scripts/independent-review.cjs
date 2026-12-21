const {assert,canonical,hash,reviewInputHash,reviewMethod,sealReview}=require('./common.cjs');
const {verifyWeb}=require('./audit-web.cjs');
const {verifyModel}=require('./audit-model.cjs');
const {verifyClimate}=require('./audit-climate.cjs');

function independentReview(articles,sources){
  const byID=new Map(sources.map(s=>[s.sourceId,s]));
  return articles.map(record=>{
    try{
      const key=(sourceId,locator)=>sourceId+'\t'+locator;
      const declared=new Map(record.claims.flatMap(c=>c.inputs).map(r=>[key(r.sourceId,r.locator),r]));
      const anchors=new Map([['answer',record.answer],...record.sections.map(s=>[s.id,s.text]),['limitations',record.limitations]]);
      assert.equal(record.claims.length,anchors.size,'Exactly one claim per checked excerpt');
      for(const claim of record.claims){
        assert.equal(claim.text,anchors.get(claim.anchor),'Evidence excerpt '+claim.anchor);
        assert(claim.inputs.length,'Missing primary fact references');
        anchors.delete(claim.anchor);
      }
      const used=new Map();
      const fact=(sourceId,locator)=>{
        const current=byID.get(sourceId)?.facts[locator];
        assert(current!==undefined&&current!==null,sourceId+' '+locator+' missing');
        const refKey=key(sourceId,locator);
        assert(declared.has(refKey),'Calculated input missing from Evidence: '+sourceId+' '+locator);
        used.set(refKey,{sourceId,locator});
        return current;
      };
      const auditor={'site-a':verifyWeb,'site-b':verifyModel,'site-c':verifyClimate}[record.siteId];
      assert(auditor,'Unknown editorial site');
      const result=auditor(record,fact);
      const {review,...body}=record;
      assert(used.size>0,'No facts checked');
      const contentHash=hash(canonical(body));
      return {id:record.id,contentHash,inputHash:reviewInputHash(record,sources),method:reviewMethod,
        check:'Independently verified the complete answer, scenario, tables, limitations and cited calculations.',
        inputs:[...used.keys()].sort().map(k=>used.get(k)),verified:result};
    }catch(error){
      throw new Error(record.id+': '+error.message,{cause:error});
    }
  });
}
function reviewAndSeal(drafts,sources){
  const review=independentReview(drafts,sources);
  return {review,records:drafts.map((draft,i)=>sealReview(draft,sources,review[i].check))};
}
function verifySeals(records,proof){
  assert.equal(records.length,proof.length);
  for(const [i,record] of records.entries()){
    const {contentHash,inputHash,method,check}=proof[i];
    assert.equal(record.review.status,'accepted',record.id+' missing independent review');
    assert.equal(record.review.contentHash,contentHash,record.id+' stale content review');
    assert.equal(record.review.inputHash,inputHash,record.id+' cited facts changed since review');
    assert.equal(record.review.method,method,record.id+' obsolete review rules');
    assert.equal(record.review.result,check,record.id+' review decision mismatch');
  }
}
module.exports={independentReview,reviewAndSeal,verifySeals};
