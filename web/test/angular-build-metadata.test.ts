import { describe, expect, it } from 'vitest';
import { calculateAngularBuildMetadata } from '../scripts/angular-build-metadata.mjs';

const index = '<link rel="stylesheet" href="/assets/angular/styles-ABCDEFGH.css"><script src="/assets/angular/main-ABCDEFGH.js" type="module"></script>';

describe('Angular build metadata', () => {
  it('changes the deployment revision when built output bytes change', () => {
    const first = calculateAngularBuildMetadata(index, new Map([
      ['main-ABCDEFGH.js', new TextEncoder().encode('first client build')],
      ['styles-ABCDEFGH.css', new TextEncoder().encode('body{}')],
    ]));
    const second = calculateAngularBuildMetadata(index, new Map([
      ['main-ABCDEFGH.js', new TextEncoder().encode('second client build')],
      ['styles-ABCDEFGH.css', new TextEncoder().encode('body{}')],
    ]));

    expect(first.revision).not.toBe(second.revision);
    expect(first.initialNames).toEqual(['main-ABCDEFGH.js', 'styles-ABCDEFGH.css']);
  });

  it('fails when the document references an asset missing from the build', () => {
    expect(() => calculateAngularBuildMetadata(index, new Map())).toThrow(/main-ABCDEFGH\.js is missing/);
  });
});
