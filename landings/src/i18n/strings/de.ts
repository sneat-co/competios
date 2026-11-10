/**
 * de overlay — partial by design.
 *
 * Empty at launch: this Feature ships the localisation machinery, not the
 * translations. Every key omitted here renders the English string from
 * `en.ts`, the gap is listed in the build's coverage report, and the build
 * succeeds because `de` is declared `strict: false` in `languages.ts`.
 * Add keys here to translate them; the type permits any subset.
 */
import type { Overlay } from './en.ts';

export const de: Overlay = {
  chrome: { nav: { techStack: 'Technik' } },
  techStack: {
    title: 'So ist Competios gebaut — Technik',
    description: 'Wie Go, Angular, Astro und Cloudflare Worker einen Wettbewerb in Competios unterstützen.',
    crumb: 'Technik', eyebrow: 'In Competios', heading: 'Die Technik hinter dem Turnierbaum',
    lede: 'Zum Technikstack gehören Sprachen, Bibliotheken und Dienste eines Produkts. Competios verbindet das Anlegen und Veröffentlichen einer Veranstaltung mit Paarungen, Ergebnissen und dem weiteren Turnierverlauf.',
    engineHeading: 'Wettbewerbsregeln in Go',
    engineBody: 'Go-Dienste modellieren Begegnungen, Teilnehmende, Ergebnisse und Tabellen. Ein geordnetes Ergebnis führt den Wettbewerb nach klaren Regeln weiter, statt eine Tabelle zwischen Runden zu kopieren.',
    appHeading: 'Arbeitsplatz für Veranstalter',
    appBody: 'Die Angular-Anwendung dient zum Anlegen von Veranstaltungen und zeigt veröffentlichte Seiten. Die Sneat-Plattform liefert Anmeldung und Bereichskontext; Competios verwaltet den Wettbewerbsablauf.',
    siteHeading: 'Eine öffentliche Domain',
    siteBody: 'Astro erstellt diese mehrsprachigen Informationsseiten als statisches HTML. Cloudflare Worker liefert sie zusammen mit Anwendung und Veranstaltungsseiten unter competios.com aus.',
    sourceLabel: 'Competios-Quellcode ansehen',
    contactLabel: 'Fragen zu Competios',
    contactHeading: 'Planst du einen Wettbewerb?',
    contactBody: 'Nenne uns Format, Teilnehmerzahl und bisherige Werkzeuge. Wir sagen dir, ob das heutige Produkt passt.',
  },
};

export default de;
