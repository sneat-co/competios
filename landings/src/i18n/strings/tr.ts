/**
 * tr overlay — partial by design.
 *
 * Empty at launch: this Feature ships the localisation machinery, not the
 * translations. Every key omitted here renders the English string from
 * `en.ts`, the gap is listed in the build's coverage report, and the build
 * succeeds because `tr` is declared `strict: false` in `languages.ts`.
 * Add keys here to translate them; the type permits any subset.
 */
import type { Overlay } from './en.ts';

export const tr: Overlay = {
  chrome: { nav: { techStack: 'Teknoloji' } },
  techStack: {
    title: 'Competios nasıl geliştirildi — teknoloji',
    description: 'Go, Angular, Astro ve Cloudflare Worker bir Competios yarışmasını nasıl destekler.',
    crumb: 'Teknoloji', eyebrow: 'Competios içinde', heading: 'Turnuva ağacının arkasındaki teknoloji',
    lede: 'Teknoloji yığını, bir ürünün dillerini, kütüphanelerini ve hizmetlerini kapsar. Competios, etkinlik oluşturma ve yayımlamayı eşleşmeler, sonuçlar ve ilerlemeyle birleştirir.',
    engineHeading: 'Go ile yarışma kuralları',
    engineBody: 'Go hizmetleri karşılaşmaları, katılımcıları, sonuçları ve sıralamaları modeller. Sıralı bir sonuç, turlar arasında tablo kopyalamadan yarışmayı açık kurallarla ilerletir.',
    appHeading: 'Organizatör çalışma alanı',
    appBody: 'Angular uygulaması etkinlik oluşturmayı ve yayımlanan sayfaları görüntülemeyi sağlar. Sneat platformu kimlik ve alan bağlamını sunar; Competios yarışma akışını yönetir.',
    siteHeading: 'Tek bir genel alan adı',
    siteBody: 'Astro bu çok dilli bilgi sayfalarını statik HTML olarak oluşturur. Cloudflare Worker bunları uygulama ve etkinlik sayfalarıyla birlikte competios.com üzerinden sunar.',
    sourceLabel: 'Competios kaynak kodunu incele',
    contactLabel: 'Competios hakkında sor',
    contactHeading: 'Bir yarışma mı planlıyorsun?',
    contactBody: 'Biçimi, olası katılımcı sayısını ve kullandığın araçları anlat. Mevcut ürünün uygun olup olmadığını söyleyelim.',
  },
};

export default tr;
