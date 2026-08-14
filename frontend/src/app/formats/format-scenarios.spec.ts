import { describe, expect, it } from 'vitest';
import { AVAILABILITY, FORMAT_SCENARIOS, findFormatScenario, snapshotAt } from './format-scenarios';

describe('tournament format scenarios', () => {
  it('covers each initial educational format with an informative middle and terminal step', () => {
    expect(FORMAT_SCENARIOS.map((scenario) => scenario.slug)).toEqual([
      'single-elimination', 'double-elimination', 'round-robin', 'swiss', 'groups-playoffs',
    ]);
    for (const scenario of FORMAT_SCENARIOS) {
      expect(scenario.defaultSnapshot).toBeGreaterThan(0);
      expect(scenario.defaultSnapshot).toBeLessThan(scenario.snapshots.length - 1);
      expect(scenario.snapshots[0]?.label).toBe('Setup');
      expect(scenario.snapshots.at(-1)?.consequence).toBeTruthy();
    }
  });

  it('clamps scenario transitions at setup and terminal snapshots', () => {
    const scenario = findFormatScenario('single-elimination')!;
    expect(snapshotAt(scenario, -1).label).toBe('Setup');
    expect(snapshotAt(scenario, 99).label).toBe('Champion');
  });

  it('does not invent an unknown format', () => {
    expect(findFormatScenario('triple-elimination')).toBeUndefined();
  });

  it('uses the availability source for every published card without promising roadmap delivery', () => {
    expect(findFormatScenario('single-elimination')?.availability).toBe('supported');
    expect(findFormatScenario('round-robin')?.availability).toBe('supported');
    expect(['double-elimination', 'swiss', 'groups-playoffs'].map((slug) => findFormatScenario(slug)?.availability)).toEqual(['on-roadmap', 'on-roadmap', 'on-roadmap']);
    expect(AVAILABILITY['on-roadmap'].explanation).toContain('without a delivery promise');
    expect(AVAILABILITY.unsupported.label).toBe('Unsupported');
  });
});
