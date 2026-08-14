import { cp, mkdir, readdir, rm } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const webRoot = join(dirname(fileURLToPath(import.meta.url)), '..');
const source = join(webRoot, '..', 'frontend', 'dist', 'competios-web', 'browser');
const destination = join(webRoot, 'public', 'assets', 'angular');
await rm(destination, { recursive: true, force: true });
await mkdir(destination, { recursive: true });
for (const entry of await readdir(source, { withFileTypes: true })) {
  // The CSR index is an Angular SSR build template, not a public document.
  if (entry.isFile() && entry.name.endsWith('.html')) continue;
  await cp(join(source, entry.name), join(destination, entry.name), { recursive: true, force: true });
}
console.log(`copied Angular browser assets to ${destination}`);
