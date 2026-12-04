import fs from 'node:fs';
import path from 'node:path';
const sha = process.env.GITHUB_SHA;
if (!/^[a-f0-9]{40}$/.test(sha || '')) throw new Error('An exact verified SHA is required');
const config = JSON.parse(fs.readFileSync('vercel.json', 'utf8'));
const knownKeys = new Set(['$schema', 'framework', 'installCommand', 'buildCommand', 'outputDirectory', 'rewrites', 'headers', 'git']);
for (const key of Object.keys(config)) if (!knownKeys.has(key)) throw new Error(`Unsupported vercel.json key: ${key}`);
for (const rule of config.headers || []) {
  for (const key of Object.keys(rule)) if (!['source', 'headers'].includes(key)) throw new Error(`Unsupported header rule key: ${key}`);
  for (const header of rule.headers) for (const key of Object.keys(header)) if (!['key', 'value'].includes(key)) throw new Error(`Unsupported header key: ${key}`);
}
for (const rule of config.rewrites || []) for (const key of Object.keys(rule)) if (!['source', 'destination'].includes(key)) throw new Error(`Unsupported rewrite key: ${key}`);
// Vite writes version.json at build time (sha + builtAt); keep it and refuse a build of another commit.
const version = JSON.parse(fs.readFileSync('web/dist/version.json', 'utf8'));
if (version.sha !== sha) throw new Error(`web/dist/version.json is for ${version.sha}, expected ${sha}`);
const output = '.vercel/output';
fs.rmSync(output, { recursive: true, force: true });
fs.mkdirSync(output, { recursive: true });
fs.cpSync('web/dist', path.join(output, 'static'), { recursive: true });
const routes = (config.headers || []).map(rule => ({ src: `^${rule.source}$`, headers: Object.fromEntries(rule.headers.map(h => [h.key, h.value])), continue: true }));
routes.push({ handle: 'filesystem' }, { src: '^/assets/.*$', status: 404 }, { src: '^/api(?:/.*)?$', status: 404 });
for (const rule of config.rewrites || []) routes.push({ src: `^${rule.source}$`, dest: rule.destination });
fs.writeFileSync(path.join(output, 'config.json'), JSON.stringify({ version: 3, routes }));
