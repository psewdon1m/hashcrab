const {tokenCost,exactUSD}=require('./money.cjs');

const price=(m,w)=>tokenCost(w[0],m.input)+tokenCost(w[1],m.out);
const money=(x,scale)=>'$'+exactUSD(x,scale);

function costDecision(slug, models, a, b, fits) {
  const eligible=(w)=>models.filter(m=>fits(m,w[0],w[1]));
  const baseline=eligible(a)[0];
  const followup=eligible(b)[0];
  const gap=followup?price(followup,b)-price(baseline,a):0n;
  const fee=(m,w)=>money(price(m,w)*BigInt(w[2]));
  const outputCost=(m,w)=>money(tokenCost(w[1],m.out));
  switch(slug){
  case 'ticket-tags': return 'If one ticket in ten needs escalation, use a mixed queue estimate. At this blend, '+baseline.label+' consumes '+money(9n*price(baseline,a)+price(baseline,b),9)+' per ticket before tools.';
  case 'summaries': return 'Longer summaries add '+money(gap)+' per call on '+baseline.label+'. This is entirely the added output volume at the same input size. Multiply that increment by the calls upgraded to extended summaries.';
  case 'contract-cards': return baseline.label+' fits clause-card extraction but the reconciliation uses '+(b[0]+b[1]-baseline.context)+' more total tokens than its context allows. Estimate '+followup.label+' for the larger work, at '+fee(followup,b)+' for the stated run.';
  case 'caption-redrafts': return 'Output is '+outputCost(baseline,b)+' per rewrite on '+baseline.label+', compared with '+outputCost(baseline,a)+' for triage. To budget a queue of rewrites, count only pieces judged to need one.';
  case 'data-dictionary': return 'At '+baseline.label+' rates, '+(price(baseline,a)/price(baseline,b))+' incremental field-note requests fit within the token cost of one rebuild. Beyond that count, compare scheduled rebuilds with the need for fresher notes.';
  case 'policy-extract': return 'Replacing the long brief with sections of at most '+baseline.output+' output tokens makes capacity feasible, but each new section may repeat policy input. At the original 65,000-token reservation this comparison prices only '+followup.label+'.';
  case 'image-alt-budget': return 'For '+baseline.label+' the additional descriptive output accounts for '+money(gap*BigInt(b[2]))+' across the stated batch. The input allocation can stay fixed if the same image descriptions or tokenized image inputs are supplied.';
  case 'localized-ui': return 'The full release sends '+(b[2]/a[2])+' times as many requests as the trial. A 25% cut in full-release requests saves '+money(price(baseline,b)*BigInt(b[2])*25n,10)+' on '+baseline.label+' at the same language-pair volumes.';
  case 'grants': return 'For '+baseline.label+', the longer evidence route uses '+money(gap)+' more per submission. If only the highest-priority 5% receive summaries, their added cost at this month’s stated volume is '+money(gap*BigInt(b[2])*5n,10)+'.';
  case 'transcript-index': return 'The long session leaves '+(baseline.context-b[0])+' tokens for output in '+baseline.label+' before reaching the context limit. The 7,000-token index needs '+(b[1]-(baseline.context-b[0]))+' more; plan a smaller index or price the eligible version.';
  case 'cli-examples': return 'For '+baseline.label+', the full guide gives '+money(tokenCost(b[1]-a[1],baseline.out))+' per call in extra output charges. If there is only one guide rather than one per changed command, price that guide once and keep the smaller call for the recurring edits.';
  case 'metadata-reruns': return 'The extra '+(b[2]-a[2])+' calls add '+money(BigInt(b[2]-a[2])*price(baseline,b))+' on '+baseline.label+'. A dedupe mechanism can be evaluated against savings in avoided reruns at '+money(price(baseline,b))+' per call.';
  case 'record-linkage': return 'At the stated volumes, screening costs '+fee(baseline,a)+' and writing match explanations costs '+fee(baseline,b)+' on '+baseline.label+'. Reducing explanation length only reduces the second item in that budget.';
  case 'doc-tables': return 'A 70,000-token CSV crosses '+baseline.label+'’s response limit by '+(b[1]-baseline.output)+' tokens. Breaking the table into files is possible only if the application can reconcile repeated headers and avoid duplicated source input.';
  case 'meeting-followup': return 'Price the two activities as consecutive stages when they both occur. The combined token budget is '+money(price(baseline,a)*BigInt(a[2])+price(baseline,b)*BigInt(b[2]))+' on '+baseline.label+'.';
  case 'incident-reports': return 'Use '+baseline.label+' for eligible alert summaries and '+followup.label+' for the '+b[2]+' oversized reconstructions. The two estimates add up to '+money(price(baseline,a)*BigInt(a[2])+price(followup,b)*BigInt(b[2]))+'.';
  case 'glossary-refresh': return 'On '+baseline.label+', one build costs as much as '+(price(baseline,a)/price(baseline,b))+' complete selective refresh calls, rounded down. This call-count comparison cannot assess whether partial editing leaves stale definitions.';
  case 'catalog-qa': return 'At promotional volume, the cost if call size stayed ordinary would be '+money(price(baseline,a)*BigInt(b[2]))+' on '+baseline.label+'. The difference from '+fee(baseline,b)+' captures the larger request and response assumptions.';
  default: throw Error(slug);
  }
}

function contextDecision(slug, models, input, output, changed, ceilings){
  const first=models[0], second=models[1];
  const firstCeil=ceilings[0], secondCeil=ceilings[1];
  const inputRoom=m=>m.context-input;
  switch(slug){
  case 'transcript-appendix': return 'The first model has '+inputRoom(first)+' tokens of context after the transcript, but can generate at most '+firstCeil+'. Reducing the appendix to '+changed+' is a direct test of the standalone output cap.';
  case 'incident-timeline': return 'The margin between required reconstruction and remaining context on '+first.label+' is '+(inputRoom(first)-output)+' tokens. Cut log volume or keep the shorter '+changed+'-token reconstruction.';
  case 'legal-clauses': return 'The payload and overhead are already '+(input-first.context)+' tokens above '+first.label+'’s context. Reducing the answer alone cannot make the submitted redlines fit.';
  case 'style-glossary': return 'Reserve '+firstCeil+' tokens at most for the answer on '+first.label+' with this glossary. The proposed longer answer requires '+(changed-firstCeil)+' more, so the closest variable to reduce is glossary or manuscript length.';
  case 'migration-diffs': return 'The patch reservation is '+(output-first.output)+' tokens above '+first.label+'’s output limit. A shorter patch fits without removing any source files.';
  case 'contract-retrieval': return 'At this retrieval volume, '+first.label+' can reserve '+firstCeil+' answer tokens. Keeping the citation budget at '+output+' leaves a deficiency of '+(output-firstCeil)+' tokens.';
  case 'field-manual': return 'The manual input alone is '+(input-first.context)+' tokens above the smaller context limit. Separate chapters or choose the larger model. The shorter checklist leaves the original input unchanged.';
  case 'ontology': return 'Both compared models reserve at most '+secondCeil+' tokens after loading the taxonomy. The alternative relation listing stays inside that combined capacity.';
  case 'ticket-history': return 'The first answer fits '+first.label+' with '+(firstCeil-output)+' tokens of spare context. The longer output misses by '+(changed-firstCeil)+' tokens. Test the final wrapped message count before relying on the small margin.';
  case 'reviewer-annotations': return 'The '+output+'-token annotation draft exceeds even '+second.label+'’s output cap by '+(output-secondCeil)+' tokens. A '+changed+'-token revision fits '+second.label+' only. To use '+first.label+', split the draft into smaller chapter requests.';
  case 'labeled-examples': return 'After including the examples, the smaller model has exactly '+firstCeil+' answer tokens of available context. The shorter option uses all of it and leaves no buffer for additional formatting.';
  case 'catalog-reconciliation': return 'The input for the full join is '+(input-first.context)+' above the smaller context limit. Requesting fewer returned matches will not restore feasibility while this full catalog is included.';
  case 'long-form-storyboard': return 'The two output caps differ by '+(second.output-first.output)+' tokens even though the storyboard input fits on either model. A '+changed+'-token export is the exact cap for '+first.label+'.';
  case 'parallel-briefs': return 'Once the brief is included, '+firstCeil+' answer tokens remain on each compared model. The short brief leaves '+(firstCeil-output)+' of those tokens unused; the expanded brief is too large.';
  case 'release-diagnostics': return second.label+' has '+secondCeil+' tokens of room after the input. The longer annotations need '+(output-secondCeil)+' more tokens. The '+changed+'-token version fits on '+second.label+'. The payload alone exceeds the context of '+first.label+'.';
  case 'chapter-index': return 'The initial index uses the entire '+firstCeil+'-token response allowance on the smaller model. Adding one token crosses that cap despite remaining combined context.';
  case 'validation-notes': return 'The first block leaves '+(firstCeil-output)+' tokens against '+first.label+'’s output cap. Any appendix whose combined reservation exceeds '+firstCeil+' requires a second call or a larger cap.';
  case 'archive-provenance': return 'At this input size the residual capacity is '+secondCeil+' on both models, so increasing the provenance map by '+(changed-output)+' crosses the usable combined limit.';
  default: throw Error(slug);
  }
}
module.exports={costDecision,contextDecision};
