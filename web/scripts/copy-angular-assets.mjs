import { cp, mkdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const webRoot = join(dirname(fileURLToPath(import.meta.url)), '..');
const source = join(webRoot, '..', 'frontend', 'dist', 'competios-web', 'browser');
const destination = join(webRoot, 'public', 'assets', 'angular');
await mkdir(destination, { recursive: true });
await cp(source, destination, { recursive: true, force: true });
console.log(`copied Angular browser assets to ${destination}`);
