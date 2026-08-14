import { ChangeDetectionStrategy, Component } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Tag } from 'primeng/tag';
import { AVAILABILITY, AVAILABILITY_LEGEND, FORMAT_SCENARIOS } from './format-scenarios';
import { ScenarioPlayerComponent } from './scenario-player.component';

@Component({
  selector: 'app-format-gallery', imports: [RouterLink, Tag, ScenarioPlayerComponent], changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <main class="page-shell">
      <section class="hero" aria-labelledby="formats-title">
        <p class="eyebrow">Tournament format explorer</p>
        <h1 id="formats-title">See how a tournament unfolds.</h1>
        <p class="lede">Follow the same eight contestants through illustrative, deterministic examples. Start in the middle, then step backward to setup or forward to the final outcome.</p>
      </section>
      <section aria-labelledby="format-list-title">
        <div class="section-heading"><p class="eyebrow">Choose a format</p><h2 id="format-list-title">Five ways to run a tournament</h2></div>
        <div class="format-grid">
          @for (scenario of scenarios; track scenario.slug) {
            <article class="format-card">
              <p class="eyebrow">{{ scenario.eyebrow }}</p><p-tag styleClass="availability-badge availability-badge--{{ scenario.availability }}" [value]="'Availability: ' + availability[scenario.availability].label" /><h3>{{ scenario.name }}</h3><p>{{ scenario.summary }}</p>
              <app-scenario-player [scenario]="scenario" [compact]="true" />
              <p class="format-card__meta">{{ scenario.matchEstimate }}</p>
              <a class="button" [routerLink]="['/tournament-formats', scenario.slug]">Learn this format <span aria-hidden="true">→</span></a>
            </article>
          }
        </div>
      </section>
      <section class="availability-legend" aria-labelledby="availability-title"><h2 id="availability-title">Competios availability</h2><ul>@for (item of availabilityLegend; track item.status) {<li><strong>{{ item.label }}:</strong> {{ item.explanation }}</li>}</ul></section>
    </main>
  `,
})
export class FormatGalleryComponent { readonly scenarios = FORMAT_SCENARIOS; readonly availability = AVAILABILITY; readonly availabilityLegend = AVAILABILITY_LEGEND; }
