/**
 * es overlay — partial by design.
 *
 * Empty at launch: this Feature ships the localisation machinery, not the
 * translations. Every key omitted here renders the English string from
 * `en.ts`, the gap is listed in the build's coverage report, and the build
 * succeeds because `es` is declared `strict: false` in `languages.ts`.
 * Add keys here to translate them; the type permits any subset.
 */
import type { Overlay } from './en.ts';

export const es: Overlay = {
  chrome: { nav: { techStack: 'Tecnología' } },
  techStack: {
    title: 'Cómo se construye Competios — tecnología',
    description: 'Cómo Go, Angular, Astro y Cloudflare Worker sostienen una competición en Competios.',
    crumb: 'Tecnología', eyebrow: 'Dentro de Competios', heading: 'La tecnología detrás del cuadro',
    lede: 'La tecnología de un producto reúne sus lenguajes, bibliotecas y servicios. Competios conecta la creación y publicación de un evento con emparejamientos, resultados y progresión.',
    engineHeading: 'Reglas de competición en Go',
    engineBody: 'Los servicios en Go modelan encuentros, participantes, resultados y clasificaciones. Un resultado ordenado hace avanzar la competición mediante reglas explícitas, sin copiar una hoja de cálculo entre rondas.',
    appHeading: 'Espacio para organizar',
    appBody: 'Angular ofrece la aplicación donde se crea un evento y se consultan sus páginas publicadas. La plataforma Sneat aporta identidad y espacios; Competios se ocupa del flujo de la competición.',
    siteHeading: 'Un dominio público',
    siteBody: 'Astro genera estas páginas informativas en varios idiomas como HTML estático. Cloudflare Worker las sirve junto con la aplicación y las páginas de eventos en competios.com.',
    sourceLabel: 'Explorar el código de Competios',
    contactLabel: 'Preguntar por Competios',
    contactHeading: '¿Tienes una competición en mente?',
    contactBody: 'Cuéntanos el formato, el número probable de participantes y las herramientas que usas. Te diremos si el producto actual encaja.',
  },
};

export default es;
