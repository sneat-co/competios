import type { TreeNode } from 'primeng/api';
import type { FormatScenario } from './format-scenarios';

type Result = Readonly<{ winner: string; loser: string }>;
const requiredResults: readonly Result[] = [
  { winner: 'A', loser: 'H' }, { winner: 'D', loser: 'E' }, { winner: 'B', loser: 'G' }, { winner: 'C', loser: 'F' },
  { winner: 'A', loser: 'D' }, { winner: 'B', loser: 'C' }, { winner: 'A', loser: 'B' },
];

function resultExists(text: string, result: Result): boolean {
  const pairing = text.includes(`${result.winner} vs ${result.loser}`) || text.includes(`${result.winner}–${result.loser}`);
  return pairing && (text.includes(`${result.winner} advances`) || text.includes(`${result.winner} champion`) || text.includes(`${result.winner} wins`));
}

/** Only a complete, unambiguous eight-player knockout projects to a tree. */
export function singleEliminationTree(scenario: FormatScenario): TreeNode[] | undefined {
  if (scenario.slug !== 'single-elimination') return undefined;
  const evidence = scenario.snapshots.flatMap((snapshot) => snapshot.matches.map((match) => `${match.pairing} ${match.result} ${snapshot.hint}`));
  if (!requiredResults.every((result) => evidence.some((text) => resultExists(text, result)))) return undefined;
  return [{ label: 'A · champion', expanded: true, children: [
    { label: 'A beat D', children: [{ label: 'A beat H' }, { label: 'D beat E' }] },
    { label: 'B beat C', children: [{ label: 'B beat G' }, { label: 'C beat F' }] },
  ] }];
}
