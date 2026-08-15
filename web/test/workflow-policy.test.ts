import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

const workflow = readFileSync(new URL('../../.github/workflows/competios-ci.yml', import.meta.url), 'utf8');
const scripts = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')) as { scripts: Record<string, string> };
const angularConfig = readFileSync(new URL('../../frontend/angular.json', import.meta.url), 'utf8');
const appConfig = readFileSync(new URL('../../frontend/src/app/app.config.ts', import.meta.url), 'utf8');
const wranglerConfig = readFileSync(new URL('../wrangler.jsonc', import.meta.url), 'utf8');
const copyAngularAssets = readFileSync(new URL('../scripts/copy-angular-assets.mjs', import.meta.url), 'utf8');
const angularMetadata = readFileSync(new URL('../scripts/angular-build-metadata.mjs', import.meta.url), 'utf8');

describe('Angular CI and deploy policy', () => {
  it('selects the web stack and cache when frontend sources or its lockfile change', () => {
    expect(workflow).toContain("- 'frontend/**'");
    expect(workflow).toContain('frontend/pnpm-lock.yaml');
  });

  it('runs Angular tests and frozen installs through the verified build path', () => {
    expect(scripts.scripts.verify).toContain('test:angular');
    expect(scripts.scripts['test:angular']).toContain('install --frozen-lockfile');
    expect(scripts.scripts['test:angular']).toContain('../frontend test');
    expect(scripts.scripts['build:angular']).toContain('install --frozen-lockfile');
    expect(scripts.scripts['build:angular']).toContain('verify-angular-ssr.mjs');
    expect(workflow).toContain('build-command: pnpm build');
    expect(workflow).toContain('curl -fsS https://competios.com/ > /dev/null');
    expect(workflow).toContain('curl -fsS https://competios.com/tournament-formats > /dev/null');
  });

  it('keeps the SSR artifact Worker-neutral and makes server HTTP fail closed onto fetch', () => {
    expect(angularConfig).toContain('"experimentalPlatform": "neutral"');
    expect(appConfig).toContain('provideHttpClient(withFetch())');
    expect(wranglerConfig).toContain('"xhr2": "./src/angular-xhr-not-supported.ts"');
  });

  it('preserves dashboard-managed Firebase and reCAPTCHA v3 variables on deploy', () => {
    expect(wranglerConfig).toContain('"keep_vars": true');
    expect(wranglerConfig).not.toContain('turnstile');
  });

  it('cleans copied Angular assets and measures an actual 120 KiB gzip budget', () => {
    expect(copyAngularAssets.indexOf('await rm(destination')).toBeLessThan(copyAngularAssets.indexOf('await cp('));
    expect(copyAngularAssets).toContain("entry.name.endsWith('.html')");
    expect(angularMetadata).toContain('gzipSync');
    expect(angularMetadata).toContain('120 * 1024');
  });
});
