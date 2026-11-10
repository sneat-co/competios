/**
 * pt overlay — partial by design.
 *
 * Empty at launch: this Feature ships the localisation machinery, not the
 * translations. Every key omitted here renders the English string from
 * `en.ts`, the gap is listed in the build's coverage report, and the build
 * succeeds because `pt` is declared `strict: false` in `languages.ts`.
 * Add keys here to translate them; the type permits any subset.
 */
import type { Overlay } from './en.ts';

export const pt: Overlay = {
  chrome: { nav: { techStack: 'Tecnologia' } },
  techStack: {
    title: 'Como o Competios é construído — tecnologia',
    description: 'Como Go, Angular, Astro e Cloudflare Worker apoiam uma competição no Competios.',
    crumb: 'Tecnologia', eyebrow: 'Dentro do Competios', heading: 'A tecnologia por trás do quadro',
    lede: 'A tecnologia de um produto reúne as linguagens, bibliotecas e serviços usados para o criar. O Competios liga a criação e publicação de um evento aos emparelhamentos, resultados e progressão.',
    engineHeading: 'Regras de competição em Go',
    engineBody: 'Os serviços em Go modelam encontros, participantes, resultados e classificações. Um resultado ordenado faz avançar a competição por regras explícitas, sem copiar uma folha de cálculo entre rondas.',
    appHeading: 'Espaço do organizador',
    appBody: 'Angular sustenta a aplicação onde se cria um evento e se consultam as páginas publicadas. A plataforma Sneat fornece identidade e espaços; o Competios gere o percurso da competição.',
    siteHeading: 'Um domínio público',
    siteBody: 'Astro gera estas páginas informativas em vários idiomas como HTML estático. Cloudflare Worker serve-as com a aplicação e as páginas dos eventos em competios.com.',
    sourceLabel: 'Explorar o código do Competios',
    contactLabel: 'Perguntar sobre o Competios',
    contactHeading: 'Tens uma competição em mente?',
    contactBody: 'Conta-nos o formato, o número provável de participantes e as ferramentas atuais. Diremos se o produto já se adequa.',
  },
};

export default pt;
