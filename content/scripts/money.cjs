const {assert}=require('./common.cjs');

function centsPerMillion(rate) {
  const match=String(rate).match(/^([0-9]+)(?:\.([0-9]{1,2}))?$/);
  assert(match,'Expected a nonnegative decimal with at most two places in the token rate');
  return BigInt(match[1])*100n+BigInt((match[2]||'').padEnd(2,'0'));
}

// Each unit is one hundred-millionth of a dollar. A cent per million tokens
// contributes one such unit per token.
function tokenCost(tokens,rate) {
  return BigInt(tokens)*centsPerMillion(rate);
}
function exactUSD(units,scale=8) {
  const negative=units<0n;
  const digits=(negative?-units:units).toString().padStart(scale+1,'0');
  const fraction=digits.slice(-scale).replace(/0+$/,'').padEnd(2,'0');
  return (negative?'-':'')+digits.slice(0,-scale)+'.'+fraction;
}
function centsUSD(units) {
  assert(units>=0);
  return exactUSD((units+500000n)/1000000n,2);
}
module.exports={tokenCost,exactUSD,centsUSD};
