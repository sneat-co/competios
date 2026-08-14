/**
 * The 30 KiB gzip budget on the application's initial JavaScript.
 *
 *   node scripts/size-budget.mjs [path-to-site.js]
 *
 * The path is optional and defaults to `web/public/assets/site.js`, which is
 * where `web`'s own build writes it. The release also runs this against the
 * MERGED distribution (`landings/dist/assets/site.js`), because that is the
 * artifact `wrangler deploy` actually publishes — a merge that dropped or
 * shadowed the entry point would otherwise ship unmeasured.
 *
 * The budget and the entry point it measures are unchanged: 30 KiB gzip on
 * `assets/site.js`. Only this script gained an argument.
 */
import { gzipSync } from "node:zlib";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

const entryPath = process.argv[2] ? resolve(process.argv[2]) : new URL("../public/assets/site.js", import.meta.url);
const gzipBytes = gzipSync(readFileSync(entryPath)).byteLength;
const maximumGzipBytes = 30 * 1024;

if (gzipBytes > maximumGzipBytes) {
  throw new Error(`initial application JavaScript at ${entryPath} is ${gzipBytes} bytes gzip; budget is ${maximumGzipBytes}`);
}

console.log(`initial application JavaScript (${entryPath}): ${gzipBytes} / ${maximumGzipBytes} bytes gzip`);
