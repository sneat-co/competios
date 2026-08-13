/**
 * Renders the champion section for a competition page.
 * On completion the organiser-confirmed winner's display name appears.
 * Until the competition is complete, an honest "not decided" state is shown.
 */
export function competitionChampionMarkup(
  champion: string | undefined,
  status: string,
  escapeHtml: (v: string) => string,
): string {
  if (champion) {
    return `<p class="champion"><span class="badge">Champion</span> ${escapeHtml(champion)}</p>`;
  }
  if (status === "completed") {
    // Completed but no champion recorded yet — should not normally happen,
    // but we handle it honestly rather than silently rendering "Not decided".
    return '<p class="empty">Champion not yet recorded. Check back shortly.</p>';
  }
  return '<p class="empty">Not decided yet. The champion is confirmed when the competition concludes.</p>';
}
