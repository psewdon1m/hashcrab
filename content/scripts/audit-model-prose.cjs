const assert=require('node:assert/strict');

// Audit-only tests for caveats and practical inferences. The calculations
// themselves are in audit-model.cjs. These checks also keep the role of each
// figure explicit when a recommendation refers to more than one workload.
const limits={
  context:/^Capacity is calculated, including any generated thinking tokens in the output budget\. If the API accepts a reservation larger than the remaining context, generation can still stop at the context limit\.$/,
  cost:/^These are hypothetical volumes\. The same token counts are assumed for each model, although model tokenizers can differ\. The estimate excludes additional tools, taxes, rebates and cache rates\.$/,
  tools:/^The result covers the documented combination or cap in the Claude Messages API\. Account limits, input validation and the model response still need separate checks\.$/,
  batch:/^Pricing covers the listed components only\. Exact matching and cache availability affect estimated reads\. Actual account access and job completion depend on the live service\.$/
};
function verifyLimits(group,text){
  assert(limits[group].test(text),'API scope and limitations');
}

const batchRule={
  deadline:/^The expiry time is a processing bound\. It does not guarantee a successful response by the deadline\.$/,
  minimum:/^The no-cache case bills the full input at standard rates\. A short prefix is processed without caching\.$/,
  ttl:/^Without caching, each use is billed at ordinary input rates\. After expiry, another creation can be needed\.$/,
  reuse:/^For a shared 10,000-token prefix, compare one five-minute write plus later eligible reads against regular input on every request\.$/,
  reuseLong:/^For 10,000 shared tokens, compare the one-hour write and later matching reads with billing every request at the standard input rate\.$/,
  rows:/^Apply the request ceiling to each batch\. Body size and account queue limits can impose a lower usable ceiling\.$/,
  megabytes:/^Apply the encoded body-size ceiling to the entire batch and check the request-count bound separately\.$/,
  stack:/^Compare standard input, uncached batch input and a conditional batch cache read\. Creation and output charges remain separate\. Displayed USD values retain their exact decimal precision\.$/,
  prewarm:/^An eligible synchronous cache pre-warm may use zero\. A batched request requires a positive response cap\.$/,
  concurrency:/^Without a cache hit, repeated input is billed at the standard rate\. Use actual usage fields to confirm that a read occurred\.$/
};
function verifyBatchNotes(kind,note,text){
  assert(text.startsWith(note+' '),'Batch example must retain the scenario note');
  assert(batchRule[kind].test(text.slice(note.length+1)),'Batch or cache billing qualification');
}
function verifyCostNotes(note,text) {
  assert(text.startsWith(note+' '),'Pricing example must retain the workload assumptions');
  const method=text.slice(note.length+1);
  assert(/^Each component uses tokens per request × request count × rate per million tokens ÷ 1,000,000\. The table and workload totals round half up to cents after adding the exact components\. The budget example retains exact USD decimals\.$/
    .test(method),'Pricing formula, units and rounding policy');
}

const capacityAdvice={
  'transcript-appendix':[/^The first model has \d+ tokens of context.*at most \d+\./,/Reducing the appendix to \d+ is a direct test of the standalone output cap\.$/],
  'incident-timeline':[/^The margin between required reconstruction and remaining context on .* is -?\d+ tokens\./,/keep the shorter \d+-token reconstruction\.$/],
  'legal-clauses':[/^The payload and overhead are already \d+ tokens above /,/Reducing the answer alone cannot make the submitted redlines fit\.$/],
  'style-glossary':[/^Reserve \d+ tokens at most for the answer on /,/requires \d+ more, so the closest variable to reduce is glossary or manuscript length\.$/],
  'migration-diffs':[/^The patch reservation is \d+ tokens above .* output limit\./,/A shorter patch fits without removing any source files\.$/],
  'contract-retrieval':[/ can reserve \d+ answer tokens\./,/Keeping the citation budget at \d+ leaves a deficiency of \d+ tokens\.$/],
  'field-manual':[/^The manual input alone is \d+ tokens above the smaller context limit\./,/The shorter checklist leaves the original input unchanged\.$/],
  ontology:[/^Both compared models reserve at most \d+ tokens/,/alternative relation listing stays inside that combined capacity\.$/],
  'ticket-history':[/^The first answer fits .* with \d+ tokens of spare context\./,/The longer output misses by \d+ tokens\./],
  'reviewer-annotations':[/^The \d+-token annotation draft exceeds even .* output cap by \d+ tokens\./,/A \d+-token revision fits .* only\./,/split the draft into smaller chapter requests\.$/],
  'labeled-examples':[/^After including the examples, the smaller model has exactly \d+ answer tokens of available context\./,/The shorter option uses all of it and leaves no buffer/],
  'catalog-reconciliation':[/^The input for the full join is \d+ above the smaller context limit\./,/fewer returned matches will not restore feasibility/],
  'long-form-storyboard':[/^The two output caps differ by \d+ tokens/,/A \d+-token export is the exact cap for /],
  'parallel-briefs':[/\d+ answer tokens remain on each compared model\./,/The short brief leaves \d+ of those tokens unused; the expanded brief is too large\.$/],
  'release-diagnostics':[/^.+ has \d+ tokens of room after the input\./,/longer annotations need \d+ more tokens\./,/The \d+-token version fits on .+\. The payload alone exceeds the context of /],
  'chapter-index':[/^The initial index uses the entire \d+-token response allowance on the smaller model\./,/Adding one token crosses that cap/],
  'validation-notes':[/^The first block leaves \d+ tokens against .* output cap\./,/appendix whose combined reservation exceeds \d+ requires a second call or a larger cap\.$/],
  'archive-provenance':[/^At this input size the residual capacity is \d+ on both models/,/increasing the provenance map by \d+ crosses the usable combined limit\.$/]
};

const budgetAdvice={
  'ticket-tags':[/^If one ticket in ten needs escalation/,/consumes \$\d+\.\d+ per ticket before tools\.$/],
  summaries:[/^Longer summaries add \$\d+\.\d+ per call on /,/entirely the added output volume at the same input size/],
  'contract-cards':[/fits clause-card extraction but the reconciliation uses \d+ more total tokens than its context allows\./,/for the larger work, at \$\d+\.\d+ for the stated run\.$/],
  'caption-redrafts':[/^Output is \$\d+\.\d+ per rewrite on .* compared with \$\d+\.\d+ for triage\./],
  'data-dictionary':[/^At .* rates, \d+ incremental field-note requests fit within the token cost of one rebuild\./],
  'policy-extract':[/^Replacing the long brief with sections of at most \d+ output tokens makes capacity feasible/,/At the original [\d,]+-token reservation this comparison prices only /],
  'image-alt-budget':[/the additional descriptive output accounts for \$\d+\.\d+ across the stated batch\./],
  'localized-ui':[/^The full release sends \d+ times as many requests as the trial\./,/cut in full-release requests saves \$\d+\.\d+ on /],
  grants:[/longer evidence route uses \$\d+\.\d+ more per submission\./,/their added cost at this month’s stated volume is \$\d+\.\d+\.$/],
  'transcript-index':[/^The long session leaves \d+ tokens for output in /,/index needs \d+ more; plan a smaller index or price the eligible version\.$/],
  'cli-examples':[/the full guide gives \$\d+\.\d+ per call in extra output charges\./],
  'metadata-reruns':[/^The extra \d+ calls add \$\d+\.\d+ on /,/savings in avoided reruns at \$\d+\.\d+ per call\.$/],
  'record-linkage':[/screening costs \$\d+\.\d+ and writing match explanations costs \$\d+\.\d+ on /,/Reducing explanation length only reduces the second item/],
  'doc-tables':[/^A [\d,]+-token CSV crosses .* response limit by \d+ tokens\./],
  'meeting-followup':[/^Price the two activities as consecutive stages when they both occur\./,/combined token budget is \$\d+\.\d+ on /],
  'incident-reports':[/for eligible alert summaries and .* for the \d+ oversized reconstructions\./,/two estimates add up to \$\d+\.\d+\.$/],
  'glossary-refresh':[/one build costs as much as \d+ complete selective refresh calls, rounded down\./],
  'catalog-qa':[/if call size stayed ordinary would be \$\d+\.\d+ on /,/difference from \$\d+\.\d+ captures the larger request and response assumptions\.$/]
};

function verifyAdvice(group,slug,text,figures,labels){
  const patterns=(group==='cost'?budgetAdvice:capacityAdvice)[slug];
  assert(patterns?.every(p=>p.test(text)),'Analytical recommendation does not support the independently checked result');
  const seen=text.match(/(?:Haiku|Sonnet|Opus) \d+\.\d+/g)||[];
  assert.deepEqual(seen,labels,'Models named in the analytical recommendation');
  const plain=text.replace(/(?:Haiku|Sonnet|Opus) \d+\.\d+/g,'model');
  assert.deepEqual(plain.match(/\$?-?\d[\d,]*(?:\.\d+)?/g)||[],figures.map(String),'Analytical figures in the explanation');
}

module.exports={verifyLimits,verifyBatchNotes,verifyCostNotes,verifyAdvice};
