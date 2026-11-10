/**
 * fr overlay — partial by design.
 *
 * Empty at launch: this Feature ships the localisation machinery, not the
 * translations. Every key omitted here renders the English string from
 * `en.ts`, the gap is listed in the build's coverage report, and the build
 * succeeds because `fr` is declared `strict: false` in `languages.ts`.
 * Add keys here to translate them; the type permits any subset.
 */
import type { Overlay } from './en.ts';

export const fr: Overlay = {
  chrome: { nav: { techStack: 'Technologies' } },
  techStack: {
    title: 'Comment Competios est construit — technologies',
    description: 'Comment Go, Angular, Astro et Cloudflare Worker soutiennent une compétition dans Competios.',
    crumb: 'Technologies', eyebrow: 'Dans Competios', heading: 'Les technologies derrière le tableau',
    lede: 'Une pile technique réunit les langages, bibliothèques et services d’un produit. Competios relie la création et la publication d’un événement aux rencontres, aux résultats et à la progression.',
    engineHeading: 'Les règles de compétition en Go',
    engineBody: 'Les services Go modélisent les rencontres, les participants, les résultats et les classements. Un résultat ordonné fait avancer la compétition selon des règles explicites, sans recopier un tableur entre les tours.',
    appHeading: 'Un espace pour organiser',
    appBody: 'Angular fournit l’application où créer un événement et consulter ses pages publiées. La plateforme Sneat apporte l’identité et les espaces; Competios gère le déroulement de la compétition.',
    siteHeading: 'Un domaine public',
    siteBody: 'Astro produit ces pages d’information multilingues en HTML statique. Cloudflare Worker les sert avec l’application et les pages des événements sur competios.com.',
    sourceLabel: 'Explorer le code de Competios',
    contactLabel: 'Une question sur Competios',
    contactHeading: 'Tu prépares une compétition ?',
    contactBody: 'Indique-nous le format, le nombre probable de participants et tes outils actuels. Nous te dirons si le produit convient aujourd’hui.',
  },
};

export default fr;
