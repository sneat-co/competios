/**
 * ru overlay — partial by design.
 *
 * Empty at launch: this Feature ships the localisation machinery, not the
 * translations. Every key omitted here renders the English string from
 * `en.ts`, the gap is listed in the build's coverage report, and the build
 * succeeds because `ru` is declared `strict: false` in `languages.ts`.
 * Add keys here to translate them; the type permits any subset.
 */
import type { Overlay } from './en.ts';

export const ru: Overlay = {
  chrome: { nav: { techStack: 'Технологии' } },
  techStack: {
    title: 'Как устроен Competios — технологии',
    description: 'Как движок на Go, приложение Angular, страницы Astro и Cloudflare Worker помогают проводить соревнования.',
    crumb: 'Технологии', eyebrow: 'Внутри Competios', heading: 'Технологии за турнирной сеткой',
    lede: 'Технологический стек — это языки, библиотеки и сервисы, на которых построен продукт. Competios связывает создание и публикацию события с парами участников, результатами и переходом в следующий раунд.',
    engineHeading: 'Правила соревнования на Go',
    engineBody: 'Сервисы на Go описывают состязания, участников, результаты и таблицы. Упорядоченный результат продвигает соревнование по явным правилам: следующая пара определяется записью события, а не скопированной таблицей.',
    appHeading: 'Рабочее место организатора',
    appBody: 'Приложение на Angular позволяет организатору создать событие, а участникам — увидеть опубликованные страницы. Общая платформа Sneat даёт вход и контекст пространства; Competios отвечает за ход соревнования.',
    siteHeading: 'Один публичный домен',
    siteBody: 'Astro собирает информационные страницы на разных языках в статический HTML. Cloudflare Worker выдаёт их вместе с приложением и страницами событий на competios.com.',
    sourceLabel: 'Исходный код Competios',
    contactLabel: 'Задать вопрос о Competios',
    contactHeading: 'Планируете соревнование?',
    contactBody: 'Расскажите о формате, числе участников и нынешних инструментах. Мы ответим, подходит ли продукт сейчас.',
  },
};

export default ru;
