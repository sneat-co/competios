import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { Message } from 'primeng/message';
import { Tag } from 'primeng/tag';
import { EVENT_API, EventApiError } from './event-api.service';
import { formatMinorAmount } from './event-form-support';
import { FulfilmentMode, TournamentDetailProjection } from './event.models';
import { FULFILMENT_MODE_OPTIONS } from './fulfilment-modes';

@Component({
  selector: 'app-event-tournament',
  imports: [RouterLink, Message, Tag],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<main class="page-shell">
    @if (loading()) {
      <p role="status">Loading tournament…</p>
    } @else if (error()) {
      <p-message severity="error" role="alert">{{ error() }}</p-message>
    } @else if (detail(); as current) {
      <a class="back-link" [routerLink]="current.eventCanonicalPath">← Back to event</a>
      <section class="hero">
        <p-tag [value]="current.tournament.lifecycle" />
        <h1>{{ current.tournament.name }}</h1>
        <p class="lede">{{ current.tournament.description }}</p>
      </section>
      <section aria-label="Tournament entry offer">
        <h2>Entry</h2>
        <p>
          {{ current.tournament.format }} · {{ current.tournament.entryKind }} ·
          {{
            current.tournament.capacity ? current.tournament.capacity + ' places' : 'Open capacity'
          }}
        </p>
        <p>
          <strong>{{
            money(current.tournament.price.amountMinor, current.tournament.price.currency)
          }}</strong>
          per entry · {{ fulfilmentLabel(current.tournament.price.fulfilmentMode) }}
        </p>
        <p>
          {{ current.tournament.enrolledCount }} enrolled
          @if (current.tournament.waitlistedCount) {
            · {{ current.tournament.waitlistedCount }} waitlisted
          }
        </p>
      </section>
      <section class="tournament-progression" aria-labelledby="progression-heading">
        <div class="tournament-progression__heading">
          <div>
            <p class="eyebrow">Live progression</p>
            <h2 id="progression-heading">Bracket and matches</h2>
          </div>
          <p>
            Names appear only with public-display approval. Everyone else keeps the same anonymous
            Contestant number throughout the tournament.
          </p>
        </div>
        @if (current.matches.length) {
          <div class="tournament-matches">
            @for (match of current.matches; track match.round + '-' + match.position) {
              <article class="tournament-match">
                <header>
                  <div>
                    <p class="eyebrow">{{ match.roundName }} · Match {{ match.position }}</p>
                    @if (match.scheduledAt) {
                      <p>
                        Scheduled
                        <time [attr.datetime]="match.scheduledAt">{{ match.scheduledAt }}</time>
                      </p>
                    } @else {
                      <p>Schedule: {{ match.schedulingStatus }}</p>
                    }
                  </div>
                  <p-tag [value]="match.status" />
                </header>
                <ol class="tournament-match__participants">
                  @for (participant of match.participants; track $index) {
                    <li>
                      <strong>{{ participant.displayName }}</strong>
                      @if (participant.rank) {
                        <span>Rank {{ participant.rank }} · {{ participant.result }}</span>
                      }
                      @if (participant.advanced === true) {
                        <span class="progression-outcome progression-outcome--advanced"
                          >Advances</span
                        >
                      } @else if (participant.advanced === false) {
                        <span class="progression-outcome progression-outcome--eliminated"
                          >Eliminated</span
                        >
                      }
                    </li>
                  }
                </ol>
              </article>
            }
          </div>
        } @else {
          <p class="empty-progression">The bracket appears after enrollment is locked.</p>
        }
      </section>

      @if (current.standings?.length) {
        <section aria-labelledby="standings-heading">
          <h2 id="standings-heading">Standings</h2>
          <div
            class="tournament-standings"
            role="region"
            aria-label="Tournament standings"
            tabindex="0"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Rank</th>
                  <th scope="col">Contestant</th>
                  <th scope="col">Played</th>
                  <th scope="col">Won</th>
                  <th scope="col">Drawn</th>
                  <th scope="col">Lost</th>
                  <th scope="col">Points</th>
                </tr>
              </thead>
              <tbody>
                @for (standing of current.standings; track standing.displayName) {
                  <tr>
                    <td>{{ standing.rank }}</td>
                    <th scope="row">{{ standing.displayName }}</th>
                    <td>{{ standing.played }}</td>
                    <td>{{ standing.wins }}</td>
                    <td>{{ standing.draws }}</td>
                    <td>{{ standing.losses }}</td>
                    <td>{{ standing.points }}</td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
        </section>
      }

      <section class="tournament-champion" aria-labelledby="champion-heading">
        <h2 id="champion-heading">Champion</h2>
        @if (current.champion) {
          <p>
            <strong>{{ current.champion }}</strong>
          </p>
        } @else {
          <p>Not decided yet. Follow the matches above as the tournament progresses.</p>
        }
      </section>
    }
  </main>`,
})
export class EventTournamentComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  private readonly api = inject(EVENT_API);
  readonly detail = signal<TournamentDetailProjection | undefined>(undefined);
  readonly loading = signal(true);
  readonly error = signal('');
  readonly eventPath = signal('');

  ngOnInit() {
    this.eventPath.set(
      ['eventSegment1', 'eventSegment2', 'eventSegment3', 'eventSegment4', 'eventSegment5']
        .map((name) => this.route.snapshot.paramMap.get(name))
        .filter((segment): segment is string => Boolean(segment))
        .join('/'),
    );
    void this.load();
  }

  async load() {
    this.loading.set(true);
    this.error.set('');
    try {
      this.detail.set(
        await this.api.getTournament(
          this.eventPath(),
          this.route.snapshot.paramMap.get('tournamentSlug') ?? '',
        ),
      );
    } catch (error) {
      this.error.set(
        error instanceof EventApiError ? error.message : 'Tournament could not be loaded.',
      );
    } finally {
      this.loading.set(false);
    }
  }

  money(amountMinor: number, currency: string) {
    return formatMinorAmount(amountMinor, currency);
  }

  fulfilmentLabel(mode: FulfilmentMode) {
    return (
      FULFILMENT_MODE_OPTIONS.find((option) => option.value === mode)?.label ?? String(mode)
    );
  }
}
