import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { EVENT_API, EventApiError } from './event-api.service';
import { EventProjection } from './event.models';
import { eventRegisterPath } from './event-registration.component';

@Component({
  selector: 'app-event-list',
  imports: [RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<main class="page-shell">
    <section class="hero">
      <p class="eyebrow">Competitions</p>
      <h1>Published events</h1>
      <p class="lede">Choose an event to see its tournaments and exact entry offers — or create one.</p>
      <a class="button" routerLink="/events/new">Create competition</a>
    </section>
    @if (loading()) {
      <p role="status">Loading events…</p>
    } @else if (error()) {
      <section class="notice notice--error" role="alert">
        <p>{{ error() }}</p>
        <button class="button button--quiet" (click)="load()">Try again</button>
      </section>
    } @else if (!events().length) {
      <section class="empty-state">
        <h2>No published events yet</h2>
        <p>Create an Event and publish it when its Tournament offers are ready.</p>
      </section>
    } @else {
      <section class="event-grid" aria-label="Events">
        @for (event of events(); track event.canonicalPath) {
          <article class="event-card">
            <p class="eyebrow">{{ event.status }}</p>
            <h2>
              <a [routerLink]="event.canonicalPath">{{ event.name }}</a>
            </h2>
            <p>
              {{ event.tournaments.length }} tournament{{
                event.tournaments.length === 1 ? '' : 's'
              }}
            </p>
            @if (canRegister(event)) {
              <a class="button" [routerLink]="registerPath(event)">Register</a>
            }
          </article>
        }
      </section>
    }
  </main>`,
})
export class EventListComponent implements OnInit {
  private readonly api = inject(EVENT_API);
  readonly events = signal<readonly EventProjection[]>([]);
  readonly loading = signal(true);
  readonly error = signal('');
  ngOnInit() {
    void this.load();
  }
  canRegister(event: EventProjection) {
    return event.tournaments.some(
      (tournament) => tournament.lifecycle === 'published' && tournament.status === 'enrolling',
    );
  }
  registerPath(event: EventProjection) {
    return eventRegisterPath(event.canonicalPath);
  }
  async load() {
    this.loading.set(true);
    this.error.set('');
    try {
      this.events.set(await this.api.listEvents());
    } catch (e) {
      this.error.set(e instanceof EventApiError ? e.message : 'Events could not be loaded.');
    } finally {
      this.loading.set(false);
    }
  }
}
