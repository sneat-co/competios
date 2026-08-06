import { gzipSync } from "node:zlib";
import { readFileSync } from "node:fs";

const entryPath = new URL("../public/assets/site.js", import.meta.url);
const gzipBytes = gzipSync(readFileSync(entryPath)).byteLength;
const maximumGzipBytes = 30 * 1024;

if (gzipBytes > maximumGzipBytes) {
  throw new Error(`initial application JavaScript is ${gzipBytes} bytes gzip; budget is ${maximumGzipBytes}`);
}

console.log(`initial application JavaScript: ${gzipBytes} / ${maximumGzipBytes} bytes gzip`);
