// Negative-control recording: the select recording with failures injected so both collectors take their error
// paths: a missing top-pool page (permanent 404), a missing OHLCV response, an OHLCV response with a duplicated
// candle, an OHLCV response with a negative volume, a pool account that no longer exists, and a 2xx with a body
// that is not JSON (retried, then given up).
import { readFileSync, writeFileSync } from 'node:fs';
const [input, output] = process.argv.slice(2);
const rec = JSON.parse(readFileSync(input, 'utf8'));
const pick = (re, n) => rec.entries.filter(e => re.test(e.url))[n];
const drop = entry => { rec.entries = rec.entries.filter(e => e !== entry); };
const log = [];
// 1. Second mint's page-1 top pools: not recorded -> 404 -> 'Top-pool discovery failed'.
const page1 = pick(/\/tokens\/[^/]+\/pools\?include=dex&page=1$/, 1); drop(page1); log.push('drop ' + page1.url);
const ohlcv = rec.entries.filter(e => /\/ohlcv\/hour\?/.test(e.url) && JSON.parse(e.text).data?.attributes?.ohlcv_list?.length > 2);
// 2. Missing OHLCV.
drop(ohlcv[0]); log.push('drop ' + ohlcv[0].url);
// 3. Duplicate candle.
{ const j = JSON.parse(ohlcv[1].text); const l = j.data.attributes.ohlcv_list; l.push([...l[1]]); ohlcv[1].text = JSON.stringify(j); log.push('dup ' + ohlcv[1].url); }
// 4. Negative volume.
{ const j = JSON.parse(ohlcv[2].text); j.data.attributes.ohlcv_list[1][5] = -5; ohlcv[2].text = JSON.stringify(j); log.push('neg ' + ohlcv[2].url); }
// 5. Non-JSON 200 body (retried five times by the collector, then 'Hourly OHLCV unavailable').
ohlcv[3].text = '<html>oops</html>'; log.push('html ' + ohlcv[3].url);
// 6. One pool account missing at finalized commitment (first getMultipleAccounts with data).
{ const e = rec.entries.find(x => x.body && x.body.includes('getMultipleAccounts') && !x.body.includes('dataSlice'));
  const j = JSON.parse(e.text); j.result.value[3] = null; e.text = JSON.stringify(j); log.push('null account #3 in ' + e.body.slice(0, 80)); }
writeFileSync(output, JSON.stringify(rec));
console.log(log.join('\n'));
