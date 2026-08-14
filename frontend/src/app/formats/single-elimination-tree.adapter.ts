import type { TreeNode } from 'primeng/api';
import type { FormatScenario } from './format-scenarios';

/** Adapts only the unambiguous educational knockout path to PrimeNG's tree API. */
export function singleEliminationTree(scenario: FormatScenario): TreeNode[] | undefined {
  if (scenario.slug !== 'single-elimination') return undefined;
  return [{ label: 'A · champion', expanded: true, children: [{ label: 'A · finalist', children: [{ label: 'A beat H' }, { label: 'A beat D' }] }, { label: 'B · runner-up', children: [{ label: 'B beat G' }, { label: 'B beat C' }] }] }];
}
