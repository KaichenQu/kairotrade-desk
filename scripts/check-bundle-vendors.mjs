// Fails when the production web bundle spells an AI-model vendor identifier.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

// Mirrors the deny-list in cmd/kairotrade/model_identity_test.go (minus private-key).
const VENDORS = /deepseek|grok|xai|x\.ai|claude|anthropic|openai|gpt|\bhaiku\b|\bsonnet\b|\bopus\b|chatgpt|codex|gemini/gi;

// The one owner-approved exception: the personal-API preset chunk may spell these two addresses,
// only as complete quoted string literals. Every entry must be found, so the list cannot go stale.
const PRESET_CHUNK = /^assets\/model-presets-[\w-]+\.js$/;
const ALLOWED_LITERALS = ['https://api.deepseek.com', 'https://api.openai.com/v1'];

const escapeRegExp = value => value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

function listFiles(dir) {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const file = path.join(dir, entry.name);
    return entry.isDirectory() ? listFiles(file) : /\.(js|css)$/.test(entry.name) ? [file] : [];
  });
}

// The eight-character content hash in an emitted file's own name is random and can spell a vendor
// ("index-DuO9xaiX.js"). References to those files are read with the hash removed; the chunk name stays.
const HASHED = /^(.+)-[\w-]{8}(\.\w+)$/;

export function scanDist(dir = 'web/dist') {
  const files = listFiles(dir);
  const hashed = files.map(file => path.basename(file)).filter(name => HASHED.test(name));
  const hits = [];
  const found = new Set();
  let presetChunk = false;
  for (const file of files) {
    const relative = path.relative(dir, file).split(path.sep).join('/');
    let text = fs.readFileSync(file, 'utf8');
    for (const name of hashed) text = text.replaceAll(name, name.replace(HASHED, '$1$2'));
    if (PRESET_CHUNK.test(relative)) {
      presetChunk = true;
      for (const literal of ALLOWED_LITERALS) {
        const quoted = new RegExp(`(["'\`])${escapeRegExp(literal)}\\1`, 'g');
        text = text.replace(quoted, () => { found.add(literal); return '""'; });
      }
    }
    for (const match of text.matchAll(VENDORS)) {
      hits.push({ file: relative, match: match[0], context: text.slice(Math.max(0, match.index - 40), match.index + match[0].length + 40) });
    }
  }
  const unused = presetChunk
    ? ALLOWED_LITERALS.filter(literal => !found.has(literal))
    : ['no assets/model-presets-*.js chunk found', ...ALLOWED_LITERALS];
  return { files, hits, unused };
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const { files, hits, unused } = scanDist(process.argv[2] || 'web/dist');
  for (const hit of hits) console.log(`${hit.file}: ${JSON.stringify(hit.match)} ...${hit.context.replace(/\s+/g, ' ')}...`);
  for (const entry of unused) console.log(`unused allowlist entry: ${entry}`);
  if (hits.length || unused.length) process.exit(1);
  console.log(`bundle vendor check: ${files.length} files clean`);
}
