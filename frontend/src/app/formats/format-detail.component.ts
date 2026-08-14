import { ChangeDetectionStrategy, Component, DOCUMENT, computed, effect, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { Tag } from 'primeng/tag';
import { Meta, Title } from '@angular/platform-browser';
import { AVAILABILITY, findFormatScenario } from './format-scenarios';
import { ScenarioPlayerComponent } from './scenario-player.component';

@Component({
  selector: 'app-format-detail', imports: [RouterLink, Tag, ScenarioPlayerComponent], changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <main class="page-shell">
      @if (scenario(); as selectedScenario) {
        <a class="back-link" routerLink="/tournament-formats">← All tournament formats</a>
        <section class="detail-hero" aria-labelledby="format-title"><p class="eyebrow">{{ selectedScenario.eyebrow }} · Illustrative rules</p><p-tag styleClass="availability-badge availability-badge--{{ selectedScenario.availability }}" [value]="'Competios availability: ' + availability[selectedScenario.availability].label + ' — ' + availability[selectedScenario.availability].explanation" /><h1 id="format-title">{{ selectedScenario.name }}</h1><p class="lede">{{ selectedScenario.summary }}</p></section>
        <div class="detail-layout">
          <app-scenario-player [scenario]="selectedScenario" />
          <aside class="format-facts" aria-label="Format guide">
            <section><h2>How this example works</h2><ul>@for (rule of selectedScenario.illustrativeRules; track rule) {<li>{{ rule }}</li>}</ul></section>
            <section><h2>When to use it</h2><p>{{ selectedScenario.bestFor }}</p></section>
            <section><h2>Fairness trade-off</h2><p>{{ selectedScenario.fairness }}</p></section>
            <section><h2>Matches and time</h2><p>{{ selectedScenario.operations }}</p><p class="format-facts__estimate">{{ selectedScenario.matchEstimate }}</p></section>
          </aside>
        </div>
        <section class="next-format" aria-labelledby="next-format-title"><p class="eyebrow">Keep exploring</p><h2 id="next-format-title">Compare another format</h2><a class="button button--quiet" routerLink="/tournament-formats">Back to all formats</a></section>
      } @else {
        <section class="not-found"><p class="eyebrow">Format not found</p><h1>That tournament format is not in this guide yet.</h1><p>Choose one of the published illustrative formats instead.</p><a class="button" routerLink="/tournament-formats">Browse tournament formats</a></section>
      }
    </main>
  `,
})
export class FormatDetailComponent {
  private readonly route = inject(ActivatedRoute);
  private readonly params = toSignal(this.route.paramMap, { initialValue: this.route.snapshot.paramMap });
  readonly scenario = computed(() => findFormatScenario(this.params().get('formatSlug')));
  readonly availability = AVAILABILITY;
  private readonly title = inject(Title);
  private readonly meta = inject(Meta);
  private readonly document = inject(DOCUMENT);

  constructor() {
    effect(() => {
      const selected = this.scenario();
      const pageTitle = selected ? `${selected.name} tournament format guide | Competios.com` : 'Tournament format not found | Competios.com';
      const canonicalPath = selected ? `/tournament-formats/${selected.slug}` : '/tournament-formats';
      this.title.setTitle(pageTitle);
      this.meta.updateTag({ name: 'description', content: selected?.summary ?? 'Browse public tournament format guides.' });
      let canonical = this.document.head.querySelector('link[rel="canonical"]') as HTMLLinkElement | null;
      if (!canonical) { canonical = this.document.createElement('link'); canonical.rel = 'canonical'; this.document.head.appendChild(canonical); }
      canonical.href = canonicalPath;
    });
  }
}
