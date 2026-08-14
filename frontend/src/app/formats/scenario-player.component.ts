import { ChangeDetectionStrategy, Component, OnDestroy, OnInit, computed, inject, input, signal } from '@angular/core';
import { isPlatformBrowser } from '@angular/common';
import { PLATFORM_ID } from '@angular/core';
import { FormatScenario, ScenarioSnapshot, snapshotAt } from './format-scenarios';
import { OrganizationChart } from 'primeng/organizationchart';
import { singleEliminationTree } from './single-elimination-tree.adapter';
import { configurePrimeNgOrganizationChartForCsp } from '../primeng-organization-chart-csp';

configurePrimeNgOrganizationChartForCsp();

@Component({
  selector: 'app-scenario-player', imports: [OrganizationChart],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <section class="scenario-player" [class.scenario-player--compact]="compact()" [attr.aria-label]="scenario().name + ' progression demo'">
      <div class="scenario-player__topline">
        <p class="scenario-player__phase">{{ snapshot().label }}</p>
        <p class="scenario-player__step">Step {{ step() + 1 }} of {{ scenario().snapshots.length }}</p>
      </div>
      <h3>{{ snapshot().headline }}</h3>
      <p class="scenario-player__hint">{{ snapshot().hint }}</p>
      <ul class="scenario-player__matches" aria-label="Illustrative matches at this step">
        @for (match of snapshot().matches; track match.round + match.pairing) {
          <li [class]="'match match--' + match.state">
            <span class="match__round">{{ match.round }}</span>
            <span>{{ match.pairing }}</span>
            <strong>{{ match.result }}</strong>
          </li>
        }
      </ul>
      @if (snapshot().standings && !compact()) {
        <table class="scenario-player__standings">
          <caption>Illustrative standings at this step</caption>
          <thead><tr><th scope="col">Rank</th><th scope="col">Contestant</th><th scope="col">Record</th></tr></thead>
          <tbody>@for (row of snapshot().standings; track row.competitor) {<tr><td>{{ row.rank }}</td><td>{{ row.competitor }}</td><td>{{ row.record }}</td></tr>}</tbody>
        </table>
      }
      <p class="scenario-player__consequence" aria-live="polite"><strong>What this means:</strong> {{ snapshot().consequence }}</p>
      @if (!compact() && knockoutTree()) {
        <section class="scenario-player__tree" aria-label="Single-elimination visual progression">
          <h4>Knockout path</h4><p-organization-chart [value]="knockoutTree()" [collapsible]="false" />
        </section>
      }
      @if (!compact()) {
        <div class="scenario-player__controls" aria-label="Scenario controls">
          <button type="button" class="button button--quiet" (click)="previous()" [disabled]="atStart()" aria-label="Show previous snapshot">Previous</button>
          <button type="button" class="button" (click)="togglePlay()" [disabled]="atEnd()" [attr.aria-label]="playing() ? 'Pause scenario animation' : 'Play scenario animation'">{{ playing() ? 'Pause' : 'Play' }}</button>
          <button type="button" class="button" (click)="next()" [disabled]="atEnd()" aria-label="Show next snapshot">Next</button>
        </div>
      } @else {
        <div class="scenario-player__controls scenario-player__controls--mini" aria-label="Mini scenario controls">
          <button type="button" class="button button--quiet" (click)="previous()" [disabled]="atStart()" aria-label="Show previous snapshot">Previous</button>
          <button type="button" class="button button--quiet" (click)="next()" [disabled]="atEnd()" aria-label="Show next snapshot">Next</button>
        </div>
      }
    </section>
  `,
})
export class ScenarioPlayerComponent implements OnInit, OnDestroy {
  readonly scenario = input.required<FormatScenario>();
  readonly compact = input(false);
  readonly step = signal(0);
  readonly playing = signal(false);
  readonly snapshot = computed<ScenarioSnapshot>(() => snapshotAt(this.scenario(), this.step()));
  readonly atStart = computed(() => this.step() === 0);
  readonly atEnd = computed(() => this.step() === this.scenario().snapshots.length - 1);
  readonly knockoutTree = computed(() => singleEliminationTree(this.scenario()));
  private readonly isBrowser = isPlatformBrowser(inject(PLATFORM_ID));
  private timer?: ReturnType<typeof setInterval>;

  ngOnInit(): void { this.step.set(this.scenario().defaultSnapshot); }
  ngOnDestroy(): void { this.stop(); }

  previous(): void { this.stop(); this.step.update((current) => Math.max(0, current - 1)); }
  next(): void { this.step.update((current) => Math.min(this.scenario().snapshots.length - 1, current + 1)); }

  togglePlay(): void {
    if (this.playing()) { this.stop(); return; }
    if (!this.isBrowser || this.atEnd()) return;
    this.playing.set(true);
    this.timer = setInterval(() => {
      if (this.atEnd()) this.stop(); else this.nextWithoutStopping();
    }, 2600);
  }

  private nextWithoutStopping(): void { this.step.update((current) => Math.min(this.scenario().snapshots.length - 1, current + 1)); }
  private stop(): void { if (this.timer) clearInterval(this.timer); this.timer = undefined; this.playing.set(false); }
}
