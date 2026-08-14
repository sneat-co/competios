import { describe, expect, it } from 'vitest';
import { findFormatScenario } from './format-scenarios';
import { singleEliminationTree } from './single-elimination-tree.adapter';

describe('single-elimination tree adapter', () => {
  it('projects the complete validated eight-player knockout graph', () => {
    const tree = singleEliminationTree(findFormatScenario('single-elimination')!);
    expect(tree?.[0]?.children?.flatMap((node) => node.children?.map((leaf) => leaf.label))).toEqual(['A beat H', 'D beat E', 'B beat G', 'C beat F']);
  });
  it('falls back when the scenario lacks an unambiguous result', () => {
    const scenario = findFormatScenario('single-elimination')!;
    expect(singleEliminationTree({ ...scenario, snapshots: scenario.snapshots.slice(0, 2) })).toBeUndefined();
  });
});
