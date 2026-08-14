import { describe, expect, it } from 'vitest';
import { calculateAngularBuildMetadata } from '../scripts/angular-build-metadata.mjs';

const index = '<link rel="stylesheet" href="/assets/angular/styles-ABCDEFGH.css"><script src="/assets/angular/main-ABCDEFGH.js" type="module"></script>';
const browserAssets = new Map([
  ['main-ABCDEFGH.js', new TextEncoder().encode('first client build')],
  ['styles-ABCDEFGH.css', new TextEncoder().encode('body{}')],
]);
const serverAssets = new Map([
  ['angular-app-engine-manifest.mjs', new TextEncoder().encode('export const engineManifest = true')],
  ['angular-app-manifest.mjs', new TextEncoder().encode('export const appManifest = true')],
  ['assets-chunks/index_csr_html.mjs', new TextEncoder().encode('export default "csr"')],
  ['assets-chunks/index_server_html.mjs', new TextEncoder().encode('export default "server"')],
  ['index.server.html', new TextEncoder().encode('<app-root></app-root>')],
  ['main.server.mjs', new TextEncoder().encode('export const app = true')],
  ['polyfills.server.mjs', new TextEncoder().encode('export const polyfills = true')],
  ['server.mjs', new TextEncoder().encode('export default handler')],
]);

describe('Angular build metadata', () => {
  it('changes the deployment revision when initial browser bytes change', () => {
    const first = calculateAngularBuildMetadata(index, browserAssets, serverAssets);
    const second = calculateAngularBuildMetadata(index, new Map([
      ['main-ABCDEFGH.js', new TextEncoder().encode('second client build')],
      ['styles-ABCDEFGH.css', new TextEncoder().encode('body{}')],
    ]), serverAssets);

    expect(first.revision).not.toBe(second.revision);
    expect(first.initialNames).toEqual(['main-ABCDEFGH.js', 'styles-ABCDEFGH.css']);
  });

  it('changes the deployment revision, but not the browser budget, on server-only byte drift', () => {
    const first = calculateAngularBuildMetadata(index, browserAssets, serverAssets);
    const changedServer = new Map(serverAssets);
    changedServer.set('server.mjs', new TextEncoder().encode('export default changedHandler'));
    const second = calculateAngularBuildMetadata(index, browserAssets, changedServer);

    expect(first.revision).not.toBe(second.revision);
    expect(first.gzipBytes).toBe(second.gzipBytes);
    expect(first.serverNames).toEqual([
      'angular-app-engine-manifest.mjs',
      'angular-app-manifest.mjs',
      'assets-chunks/index_csr_html.mjs',
      'assets-chunks/index_server_html.mjs',
      'index.server.html',
      'main.server.mjs',
      'polyfills.server.mjs',
      'server.mjs',
    ]);
  });

  it('hashes server artifacts in stable relative-path order', () => {
    const reversedServerAssets = new Map([...serverAssets].reverse());
    expect(calculateAngularBuildMetadata(index, browserAssets, reversedServerAssets).revision).toBe(
      calculateAngularBuildMetadata(index, browserAssets, serverAssets).revision,
    );
  });

  it('fails when the document references an asset missing from the build', () => {
    expect(() => calculateAngularBuildMetadata(index, new Map(), serverAssets)).toThrow(/main-ABCDEFGH\.js is missing/);
  });

  it('fails closed when required server artifacts are absent', () => {
    expect(() => calculateAngularBuildMetadata(index, browserAssets, new Map())).toThrow(/no SSR server artifacts/);
    const incompleteServerAssets = new Map(serverAssets);
    incompleteServerAssets.delete('server.mjs');
    expect(() => calculateAngularBuildMetadata(index, browserAssets, incompleteServerAssets)).toThrow(/required SSR artifact server\.mjs is missing/);
  });
});
