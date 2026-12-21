import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { request as requestHTTP } from 'node:http';
import { request as requestHTTPS } from 'node:https';
import { setTimeout as delay } from 'node:timers/promises';
import { dirname, join } from 'node:path';
import { Client, StreamableHTTPClientTransport } from '@modelcontextprotocol/client';

const [endpoint, catalogFile, authority] = process.argv.slice(2);
const catalog = JSON.parse(readFileSync(catalogFile, 'utf8'));
const host = catalog.host;
const version = '2026-07-28';
const counters = { requests: 0, responseBytes: 0 };
let last = 0;
const wireRequest = async (target, init) => {
  const headers = new Headers(init?.headers);
  headers.set('host', host);
  const response = await new Promise((resolve, reject) => {
    const request = authority ? requestHTTPS : requestHTTP;
    const transportOptions = authority ? {
      ca: readFileSync(authority),
      lookup: (_host, options, done) => options.all
        ? done(null, [{ address: '127.0.0.1', family: 4 }]) : done(null, '127.0.0.1', 4)
    } : {};
    const req = request(target, {
      method: init?.method, headers: Object.fromEntries(headers), signal: init?.signal, ...transportOptions
    }, res => {
      const chunks = [];
      res.on('data', chunk => chunks.push(chunk));
      res.on('error', reject);
      res.on('end', () => resolve(new Response([204, 205, 304].includes(res.statusCode)
        ? null : Buffer.concat(chunks), { status: res.statusCode, headers: res.headers })));
    });
    req.on('error', reject);
    req.end(init?.body);
  });
  counters.requests++;
  counters.responseBytes += (await response.clone().arrayBuffer()).byteLength;
  return response;
};
const fetchImpl = async (target, init) => {
  const now = performance.now();
  if (last && now - last < 22) await delay(22 - (now - last));
  last = performance.now();
  return wireRequest(target, init);
};
const transport = new StreamableHTTPClientTransport(new URL(endpoint), { fetch: fetchImpl });
const client = new Client({ name: 'hashcrab-stage04-check', version: '1.0.0' },
  { versionNegotiation: { mode: { pin: version } } });

let publications = 0;
let fragments = 0;
let resources = 0;
const release = dirname(dirname(catalogFile));
const model = JSON.parse(readFileSync(join(release, 'twins-manifest.json'), 'utf8'));
const sources = new Map(JSON.parse(readFileSync('content/editorial/sources.json', 'utf8')).map(item => [item.sourceId, item]));
const truth = new Map(JSON.parse(readFileSync('content/editorial/records.json', 'utf8')).map(item => [item.id, item]));
const routeIndex = new Map(model.routes.map(item => [item.pageId + ' ' + item.routeClass, item]));
const readRoute = (id, type) => readFileSync(join(release, routeIndex.get(id + ' ' + type).file));
const entities = new Map([['&#39;',"'"],['&#34;','"'],['&lt;','<'],['&gt;','>'],['&amp;','&']]);
const decodeHTML = value => value.replace(/&#39;|&#34;|&lt;|&gt;|&amp;/g, match => entities.get(match));
const extraction = Object.fromEntries(['v1HTML','v0HTML','evidence','mcp'].map(key => [key, { passed: 0, reads: 0, bytes: 0 }]));
const bySource = new Map(model.pairs.map(pair => [pair.sourceId, pair]));
await client.connect(transport);
try {
  const { tools } = await client.listTools();
  assert.deepEqual(tools.map(tool => tool.name).sort(), [
    'get_evidence', 'get_publication', 'list_publications', 'search_evidence'
  ]);
  const call = async (name, args) => (await client.callTool({ name, arguments: args })).structuredContent;
  const ids = [];
  let cursor;
  do {
    const page = await call('list_publications', { limit: 7, ...(cursor && { cursor }) });
    assert.ok(page.items.length <= 7);
    ids.push(...page.items.map(item => item.id));
    cursor = page.nextCursor;
  } while (cursor);
  assert.deepEqual(ids, catalog.publications.map(item => item.id));
  for (const expected of catalog.publications) {
    const report = truth.get(expected.sourceId);
    assert.equal(expected.question, report.question);
    assert.equal(expected.answer, report.answer);
    const pair = bySource.get(expected.sourceId);
    for (const [key, id] of [['v1HTML', pair.v1PageId], ['v0HTML', pair.v0PageId]]) {
      const raw = readRoute(id, 'content_html');
      const html = raw.toString('utf8');
      const answer = html.match(/<p class="summary" id="answer">([^<]+)<\/p>/)[1];
      assert.equal(decodeHTML(answer), report.answer);
      for (const claim of report.claims) {
        assert.ok(html.includes('id="' + claim.anchor + '"'));
        for (const ref of claim.inputs) {
          assert.ok(decodeHTML(html).includes(sources.get(ref.sourceId).url));
          assert.ok(decodeHTML(html).includes(ref.locator));
        }
      }
      extraction[key].passed++;
      extraction[key].reads++;
      extraction[key].bytes += raw.length;
    }
    const raw = readRoute(expected.id, 'content_evidence');
    const evidence = JSON.parse(raw);
    assert.deepEqual(evidence.publication, expected);
    assert.deepEqual(evidence.items, catalog.fragments.filter(item => item.pageId === expected.id));
    extraction.evidence.passed++;
    extraction.evidence.reads++;
    extraction.evidence.bytes += raw.length;
    const before = { ...counters };
    assert.deepEqual(await call('get_publication', { id: expected.id }), expected);
    for (const id of expected.fragments) {
      const fragment = await call('get_evidence', { id });
      assert.deepEqual(fragment, catalog.fragments.find(item => item.id === id));
    }
    extraction.mcp.passed++;
    extraction.mcp.reads += counters.requests - before.requests;
    extraction.mcp.bytes += counters.responseBytes - before.responseBytes;
    publications++;
  }
  for (const expected of catalog.fragments) {
    const claim = truth.get(expected.sourceId).claims.find(item => item.id === expected.id);
    assert.equal(expected.text, claim.text);
    assert.equal(expected.context, claim.context);
    assert.equal(expected.anchor, claim.anchor);
    for (const [i, ref] of claim.inputs.entries()) {
      const actual = expected.sources[i];
      const original = sources.get(ref.sourceId);
      assert.equal(actual.locator, ref.locator);
      assert.equal(actual.url, original.url);
      assert.deepEqual(actual.values, original.facts[ref.locator]);
    }
    assert.deepEqual(await call('get_evidence', { id: expected.id }), expected);
    fragments++;
  }
  const actualURI = new Set();
  cursor = undefined;
  do {
    const page = await client.listResources(cursor ? { cursor } : {});
    for (const resource of page.resources) {
      assert.ok(!actualURI.has(resource.uri));
      actualURI.add(resource.uri);
      const result = await client.readResource({ uri: resource.uri });
      const data = JSON.parse(result.contents[0].text);
      if (resource.uri.includes('/article/')) {
        assert.deepEqual(data, catalog.publications.find(item => item.id === data.id));
      } else if (resource.uri.includes('/fragment/')) {
        assert.deepEqual(data, catalog.fragments.find(item => item.id === data.id));
      } else {
        assert.ok(data);
      }
      resources++;
    }
    cursor = page.nextCursor;
  } while (cursor);
  assert.equal(resources, catalog.fragments.length + catalog.publications.length + 3);
  const batch = await call('list_publications', { limit: 7 });
  await assert.rejects(call('list_publications', { limit: 7, cursor: batch.nextCursor, hub: 'foreign' }));
  await assert.rejects(call('get_publication', { id: catalog.publications[0].id.replace(/^site-c/, 'site-d') }));
  await assert.rejects(call('get_evidence', { id: 42 }));
  for (const old of model.legacyRoutes ?? []) {
    await assert.rejects(call('get_publication', { id: old.previousId }));
    await assert.rejects(client.readResource({ uri: `https://${host}/api/public/v1/resources/article/${old.previousId}` }));
  }
  const search = await call('search_evidence', { q: 'normal', limit: 7 });
  assert.ok(search.items.length > 0);

  const request = (method, variations = {}) => {
    const { headers, params, url, unpaced } = variations;
    return (unpaced ? wireRequest : fetchImpl)(url ?? endpoint, {
      method: 'POST',
      headers: {
        'content-type': 'application/json', accept: 'application/json, text/event-stream',
        'mcp-protocol-version': version, 'mcp-method': method, ...headers
      },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params: {
        _meta: { 'io.modelcontextprotocol/protocolVersion': version }, ...params
      } })
    });
  };
  assert.equal((await request('server/discover', { headers: { Origin: 'https://outside.example' } })).status, 403);
  for (const [options, code] of [
    [{ headers: { 'mcp-method': 'tools/list' } }, -32020],
    [{ headers: { 'mcp-protocol-version': '2025-11-25' }, params: {
      _meta: { 'io.modelcontextprotocol/protocolVersion': '2025-11-25' }
    } }, -32022]
  ]) {
    const response = await request('server/discover', options);
    assert.equal(response.status, 400);
    assert.equal((await response.json()).error.code, code);
  }
  const missing = await request('management/write');
  assert.equal(missing.status, 404);
  assert.equal((await missing.json()).error.code, -32601);
  const marker = 'twins-privacy-marker-synthetic-7014';
  const privateMarker = await request('tools/call', {
    headers: { 'mcp-name': 'search_evidence', cookie: `session=${marker}`, authorization: `Bearer ${marker}`,
      referer: `https://chatgpt.com/?q=${marker}` },
    params: { name: 'search_evidence', arguments: { q: marker } }
  });
  assert.equal(privateMarker.status, 200);
  assert.ok(!privateMarker.headers.has('x-hashcrab-mcp-operation') || !authority);
  assert.ok(!(await privateMarker.text()).includes(marker));
  const wrongTool = await request('tools/call', { headers: { 'mcp-name': 'get_evidence' }, params: {
    name: 'get_publication', arguments: { id: catalog.publications[0].id }
  } });
  assert.equal(wrongTool.status, 400);
  assert.equal((await wrongTool.json()).error.code, -32020);
  for (const name of ['list_publications', 'search_evidence']) {
    const base = name === 'search_evidence' ? { q: 'normal' } : {};
    for (const limit of [0, null, -1, 1.5, '7', 37]) {
      const invalid = await request('tools/call', { headers: { 'mcp-name': name },
        params: { name, arguments: { ...base, limit } } });
      assert.equal(invalid.status, 400);
      assert.equal((await invalid.json()).error.code, -32602);
    }
    for (const args of [base, { ...base, limit: 1 }]) {
      const valid = await request('tools/call', { headers: { 'mcp-name': name }, params: { name, arguments: args } });
      assert.equal(valid.status, 200);
      const body = await valid.json();
      assert.ok(Array.isArray(body.result.structuredContent.items));
      assert.ok(body.result.structuredContent.items.length <= (args.limit ?? 7));
    }
  }
  assert.equal((await request('tools/list', { params: { cursor: 'over-budget'.repeat(2000) } })).status, 413);
  await delay(1200);
  const burst = await Promise.all(Array.from({ length: 140 }, () => request('ping', { unpaced: true })));
  const throttled = burst.filter(result => result.status === 429).length;
  assert.ok(throttled > 0);
  assert.ok(burst.every(result => [200, 429].includes(result.status)));
  await delay(1200);
  assert.equal((await request('ping')).status, 200);
  console.log(JSON.stringify({ sdk: '@modelcontextprotocol/client@2.5.0', version, publications, fragments,
    resources, toolCount: tools.length, pagination: 7, negativeChecks: 9, withdrawnIds: model.legacyRoutes?.length ?? 0,
    throttled, recovered: true, extraction, ...counters }, null, 2));
} finally {
  await client.close();
}

