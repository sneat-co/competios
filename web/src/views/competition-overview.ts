import type { PublicCompetitionProjection, PublicDates, PublicCapacity } from "../contracts";

type PublicationStatus = PublicCompetitionProjection["status"];

export function statusLabel(status: PublicationStatus): string {
  switch (status) {
    case "enrolling":
      return "Enrolling";
    case "locked":
      return "Entries locked";
    case "in-progress":
      return "In progress";
    case "completed":
      return "Completed";
  }
}

export function datesMarkup(value: PublicDates): string {
  if (value === "not-announced") return "Dates not announced";
  return value.endsAt ? `${value.startsAt} – ${value.endsAt}` : `Starts ${value.startsAt}`;
}

export function capacityMarkup(value: PublicCapacity): string {
  return `${value.confirmed} confirmed · ${value.minimum} minimum · ${value.target} target · ${value.maximum} maximum`;
}

export function competitionOverviewMarkup(competition: PublicCompetitionProjection, escapeHtml: (v: string) => string, seriesLink: string): string {
  const statusMarkup = `<p><span class="status">${escapeHtml(statusLabel(competition.status))}</span></p>`;
  // Note: format field is not present in PublicCompetitionProjection (backend follow-up).
  // We omit a format line and render sections that work for both knockout and round-robin.
  return `${statusMarkup}${seriesLink}<p>${escapeHtml(datesMarkup(competition.dates))}</p><p>${escapeHtml(capacityMarkup(competition.capacity))}</p>`;
}
