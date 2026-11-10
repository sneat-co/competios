/**
 * uk overlay — partial by design.
 *
 * Empty at launch: this Feature ships the localisation machinery, not the
 * translations. Every key omitted here renders the English string from
 * `en.ts`, the gap is listed in the build's coverage report, and the build
 * succeeds because `uk` is declared `strict: false` in `languages.ts`.
 * Add keys here to translate them; the type permits any subset.
 */
import type { Overlay } from './en.ts';

export const uk: Overlay = {
  chrome: { nav: { techStack: 'Технології' } },
  techStack: {
    title: 'Як побудовано Competios — технології',
    description: 'Як Go, Angular, Astro та Cloudflare Worker підтримують змагання в Competios.',
    crumb: 'Технології', eyebrow: 'Усередині Competios', heading: 'Технології турнірної сітки',
    lede: 'Технологічний стек — це мови, бібліотеки й сервіси, з яких створено продукт. Competios пов’язує створення та публікацію події з парами учасників, результатами й просуванням у турнірі.',
    engineHeading: 'Правила змагання на Go',
    engineBody: 'Сервіси Go моделюють матчі, учасників, результати й таблиці. Упорядкований результат просуває змагання за явними правилами без копіювання таблиці між раундами.',
    appHeading: 'Робочий простір організатора',
    appBody: 'Застосунок на Angular дає змогу створити подію та переглядати її опубліковані сторінки. Платформа Sneat забезпечує вхід і контекст простору; Competios керує перебігом змагання.',
    siteHeading: 'Один публічний домен',
    siteBody: 'Astro збирає ці багатомовні інформаційні сторінки у статичний HTML. Cloudflare Worker віддає їх разом із застосунком і сторінками подій на competios.com.',
    sourceLabel: 'Переглянути код Competios',
    contactLabel: 'Запитати про Competios',
    contactHeading: 'Плануєте змагання?',
    contactBody: 'Розкажіть про формат, кількість учасників і поточні інструменти. Ми скажемо, чи підходить продукт уже зараз.',
  },
};

export default uk;
