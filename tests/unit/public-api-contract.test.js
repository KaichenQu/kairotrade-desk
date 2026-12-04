const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { execFileSync } = require('node:child_process');
const path = require('node:path');
const os = require('node:os');

test('the public route inventory agrees with the guest fixture and has no private stream route', () => {
  const source = fs.readFileSync('internal/core/http.go', 'utf8');
  const publicGET = source.split('switch r.URL.Path {')[2].split('return true')[0];
  const routes = [...publicGET.matchAll(/"(\/api\/[^" ]+)"/g)].map(match => match[1]);
  const fixture = fs.readFileSync('tests/guest-access.spec.js', 'utf8').split('async function fixture')[0];
  for (const route of routes.filter(route => !route.endsWith('/callback') && route !== '/api/sentiment/targets')) assert.ok(fixture.includes(`"${route}"`), route);
  for (const route of ['/api/chat', '/api/research/run', '/api/live', '/api/live/ticket', '/api/journal', '/api/notes']) assert.ok(!routes.includes(route), route);
});

test('the client publicAPI list equals the server public list (callbacks, webhooks and token-authenticated admin and machine routes are server-only)', () => {
  const server = fs.readFileSync('internal/core/http.go', 'utf8').split('func publicRequest')[1].split('\n}\n')[0];
  const routes = block => [...block.matchAll(/"(\/api\/[^" ]+)"/g)].map(match => match[1]);
  const serverOnly = route => route.endsWith('/callback') || ['/api/afdian/webhook', '/api/stripe/webhook', '/api/admin/redemption-codes', '/api/sentiment/targets', '/api/sentiment/ingest'].includes(route);
  const serverGET = routes(server.split('switch r.URL.Path {')[2]).filter(route => !serverOnly(route)).sort();
  const serverPOST = routes(server.split('switch r.URL.Path {')[1].split('}')[0]).filter(route => !serverOnly(route)).sort();
  const client = fs.readFileSync('web/src/lib/accountAccess.ts', 'utf8').split('export function publicAPI')[1].split('export function previewAPI')[0];
  const clientGET = routes(client.split('].includes')[0]).sort();
  const clientPOST = routes(client.split('].includes')[1]).sort();
  assert.ok(serverGET.length > 8 && serverPOST.length === 1);
  assert.deepEqual(clientGET, serverGET);
  assert.deepEqual(clientPOST, serverPOST);
});

test('previewAPI lists only endpoints the web still calls', () => {
  const preview = fs.readFileSync('web/src/lib/accountAccess.ts', 'utf8').split('export function previewAPI')[1];
  assert.ok(preview.includes('ai-signals\\/record') && preview.includes('|live)'));
  assert.ok(preview.includes('intraday-signals') && preview.includes('research\\/(?:run|capabilities)'));
  assert.ok(!/\|token\b/.test(preview));
});

test('the unit gate contains no retired implementation and the browser gate is Vite-only', () => {
 const pkg=JSON.parse(fs.readFileSync('package.json','utf8'));
 for (const file of pkg.scripts['test:unit'].split(' ').slice(2)) assert.ok(!fs.readFileSync(file,'utf8').match(/require\([^)]*reference\/node/),file);
 const config=fs.readFileSync('playwright.config.js','utf8');
 assert.ok(config.includes('process.env.KAIRO_VITE_ONLY'));
 assert.ok(config.includes('research-workspace.spec.js') && config.includes('guest-access.spec.js'));
});

test('prebuilt frontend carries the exact SHA and keeps API and missing assets outside SPA fallback', () => {
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'kairo-vercel-contract-'));
 try {
  fs.mkdirSync(path.join(dir,'web/dist'),{recursive:true});
  fs.writeFileSync(path.join(dir,'web/dist/index.html'),'<main>fixture</main>');
  fs.copyFileSync('vercel.json',path.join(dir,'vercel.json'));
  const sha='a'.repeat(40);
  const prepare=env=>execFileSync(process.execPath,[path.resolve('scripts/prepare-vercel.mjs')],{cwd:dir,env:{PATH:process.env.PATH,...env},stdio:'pipe'});
  // Vite's version marker writes this at build time; packaging must keep its builtAt.
  const builtAt='2026-10-24T01:02:03.000Z';
  fs.writeFileSync(path.join(dir,'web/dist/version.json'),JSON.stringify({sha,builtAt}));
  assert.throws(() => prepare({GITHUB_SHA:'b'.repeat(40)}), /version\.json is for a{40}, expected b{40}/);
  prepare({GITHUB_SHA:sha});
  const root=path.join(dir,'.vercel/output');
  const version=JSON.parse(fs.readFileSync(path.join(root,'static/version.json'),'utf8'));
  assert.deepEqual(version,{sha,builtAt});
  const config=JSON.parse(fs.readFileSync(path.join(root,'config.json'),'utf8'));
  for (const url of ['/api','/api/chat','/assets/missing.js']) {
   const rule=config.routes.find(r=>r.src && new RegExp(r.src).test(url) && !r.continue);
   assert.equal(rule.status,404,url);
  }
  assert.equal(config.version,3);
  const cache=url=>config.routes.find(r=>r.src && r.continue && new RegExp(r.src).test(url) && r.headers['Cache-Control'])?.headers['Cache-Control'];
  assert.equal(cache('/version.json'),'no-cache');
  assert.equal(cache('/assets/index-abc123.js'),'public, max-age=31536000, immutable');
  const extra = JSON.parse(fs.readFileSync(path.join(dir,'vercel.json'),'utf8'));
  extra.redirects = [{source:'/old',destination:'/new',permanent:true}];
  fs.writeFileSync(path.join(dir,'vercel.json'),JSON.stringify(extra));
  assert.throws(() => execFileSync(process.execPath,[path.resolve('scripts/prepare-vercel.mjs')],{cwd:dir,env:{PATH:process.env.PATH,GITHUB_SHA:sha},stdio:'pipe'}), /Unsupported vercel.json key: redirects/);
 } finally {fs.rmSync(dir,{recursive:true,force:true});}
});
