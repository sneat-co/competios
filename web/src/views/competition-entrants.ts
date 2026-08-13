import type { PublicEntrant } from "../contracts";

/**
 * Renders the entrants section for an offline / participant-scheduled
 * competition. Offline entrants are individual people (not creator + champion
 * pairs): the backend populates `displayName` with the person's name and
 * leaves `creatorDisplayName` / `communityChampionDisplayName` empty for this
 * profile. We render `displayName` as the primary identity and show the pair
 * sub-labels only when both are non-empty (online qualifier profile).
 *
 * Backend follow-up: confirm the backend sets `displayName` for offline
 * participants and leaves the pair fields empty, or add a dedicated field
 * (e.g. `kind: "person" | "creator-champion-pair"`) to PublicEntrantDTO so
 * the worker can render unambiguously.
 */
export function competitionEntrantsMarkup(entrants: readonly PublicEntrant[] | undefined, escapeHtml: (v: string) => string): string {
  if (!entrants || entrants.length === 0) {
    return '<p class="empty">No entrants have been confirmed yet. The organiser adds participants before entries lock.</p>';
  }
  const cards = entrants.map((entrant) => {
    const isPair = entrant.creatorDisplayName.length > 0 && entrant.communityChampionDisplayName.length > 0;
    const sub = isPair
      ? `<p class="meta">${escapeHtml(entrant.creatorDisplayName)} + ${escapeHtml(entrant.communityChampionDisplayName)}</p>`
      : "";
    return `<article class="card"><h3>${escapeHtml(entrant.displayName)}</h3>${sub}</article>`;
  });
  return `<div class="grid">${cards.join("")}</div>`;
}
