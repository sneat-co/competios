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

  it('keeps the published progression invariants explicit', () => {
    const knockout = findFormatScenario('single-elimination')!;
    expect(knockout.snapshots.at(-1)?.consequence).toContain('one loss');
    expect(knockout.snapshots.some((step) => step.matches.some((match) => match.pairing === 'A vs D' && match.result.includes('A')))).toBe(true);
    const doubleElimination = findFormatScenario('double-elimination')!;
    expect(doubleElimination.operations).toContain('fifteen if');
    expect(doubleElimination.snapshots.at(-1)?.consequence).toContain('two losses');
    const swiss = findFormatScenario('swiss')!;
    expect(swiss.snapshots.map((step) => step.matches.map((match) => match.pairing).join(' ')).join(' ')).toContain('A–B · C–E · D–F · G–H');
    expect(swiss.snapshots.at(-1)?.consequence).toContain('Nobody is knocked out');
    const roundRobin = findFormatScenario('round-robin')!;
    expect(roundRobin.matchEstimate).toContain('28 matches · 7 rounds');
    expect(roundRobin.snapshots.at(-1)?.standings).toHaveLength(8);
    const groups = findFormatScenario('groups-playoffs')!;
    expect(groups.snapshots.some((step) => step.consequence.includes('A and B advance to the final'))).toBe(true);
  });
});
