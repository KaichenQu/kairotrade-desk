import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const cwd = fileURLToPath(new URL('..', import.meta.url));
const apiBase = process.env.VITE_API_BASE_URL;
let apiOrigin;
try {
  apiOrigin = new URL(apiBase);
} catch {
  throw new Error('VITE_API_BASE_URL must be an HTTPS origin');
}
if (apiOrigin.protocol !== 'https:' || (apiBase !== apiOrigin.origin && apiBase !== apiOrigin.origin + '/')) {
  throw new Error('VITE_API_BASE_URL must be an HTTPS origin');
}
if (!/^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$/.test(process.env.KAIRO_IOS_BUNDLE_ID || '')) {
  throw new Error('KAIRO_IOS_BUNDLE_ID must match the Xcode product bundle identifier');
}
const env = {
  ...Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('VITE_'))),
  KAIRO_NATIVE_BUILD: '1',
  VITE_API_BASE_URL: apiOrigin.origin,
};
for (const args of [['run', 'build'], ['exec', '--', 'cap', 'sync', 'ios']]) {
  const result = spawnSync('npm', args, { cwd, env, stdio: 'inherit' });
  if (result.error) throw result.error;
  if (result.status !== 0) process.exit(result.status ?? 1);
}
