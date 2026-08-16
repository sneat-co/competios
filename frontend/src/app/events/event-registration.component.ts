import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  OnInit,
  computed,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormBuilder, FormControl, FormGroup, ReactiveFormsModule, Validators } from '@angular/forms';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { Checkbox } from 'primeng/checkbox';
import { InputText } from 'primeng/inputtext';
import { Message } from 'primeng/message';
import { Tag } from 'primeng/tag';
import { EVENT_API, EventApiError } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import {
  EventProjection,
  EventRegistration,
  RegistrationDraft,
  RegistrationOffer,
  RegistrationSelectionInput,
} from './event.models';
import { formatMinorAmount, newEventCommandID, utf8Length } from './event-form-support';

const DRAFT_PREFIX = 'competios:event-registration-draft:';
const MAX_SELECTIONS = 2;

type RowControls = {
  slug: FormControl<string>;
  tournamentId: FormControl<string>;
  displayName: FormControl<string>;
  publicDisplayName: FormControl<boolean>;
  rosterUserIds: FormControl<string>;
};

type DraftShape = Readonly<{
  commandID: string;
  selectedSlugs: readonly string[];
  rows: readonly Readonly<{
    slug: string;
    displayName: string;
    publicDisplayName: boolean;
    rosterUserIds: string;
  }>[];
}>;

@Component({
  selector: 'app-event-registration',
  imports: [RouterLink, ReactiveFormsModule, Checkbox, InputText, Message, Tag],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<main class="page-shell">
    @if (event(); as current) {
      <a class="back-link" [routerLink]="current.canonicalPath">← {{ current.name }}</a>
    } @else {
      <a class="back-link" routerLink="/events">← Events</a>
    }
    <section class="hero">
      <p class="eyebrow">Participant registration</p>
      <h1>Register</h1>
      <p class="lede">
        Fill everything in first. Sign-in happens only when you submit — your draft stays on this
        device until then.
      </p>
    </section>

    @if (loading()) {
      <p role="status">Loading registration offers…</p>
    } @else if (error()) {
      <p-message severity="error" role="alert">{{ error() }}</p-message>
    } @else if (receipt(); as result) {
      <section class="notice" role="status">
        <h2>{{ result.succeeded ? 'Registration received' : 'Registration in progress' }}</h2>
        <p>Reference <code>{{ result.registrationId }}</code></p>
        <ul class="entry-list">
          @for (child of result.children; track child.tournamentId) {
            <li>
              <strong>{{ offerName(child.tournamentId) }}</strong>
              — {{ child.status }} · {{ child.phase }}
              @if (child.detail) {
                <small>{{ child.detail }}</small>
              }
              @if (child.phase === 'awaiting_checkout') {
                <small>
                  Payment checkout is handled outside this form. Keep this reference; you can retry
                  the same submission to resume.
                </small>
              }
            </li>
          }
        </ul>
        <a class="button" [routerLink]="event()?.canonicalPath ?? '/events'">Back to event</a>
      </section>
    } @else if (!openTournaments().length) {
      <section class="empty-state">
        <h2>Registration is not open</h2>
        <p>No tournament on this event is accepting entries right now.</p>
      </section>
    } @else {
      <form [formGroup]="form" (ngSubmit)="submit()" novalidate>
        <fieldset>
          <legend>Tournaments (choose 1–2)</legend>
          <div class="event-grid">
            @for (tournament of openTournaments(); track tournament.slug) {
              <label class="event-card">
                <input
                  type="checkbox"
                  [checked]="selectedSlugs().includes(tournament.slug)"
                  (change)="toggleSlug(tournament.slug, $event)"
                />
                <span>
                  <strong>{{ tournament.name }}</strong>
                  <br />
                  {{ money(tournament.price.amountMinor, tournament.price.currency) }} ·
                  {{ tournament.entryKind }} · {{ tournament.format }}
                </span>
              </label>
            }
          </div>
          @if (selectionError()) {
            <p-message severity="error" role="alert">{{ selectionError() }}</p-message>
          }
        </fieldset>

        @if (draft(); as offers) {
          <fieldset formArrayName="rows">
            <legend>Your entry</legend>
            @for (offer of offers.offers; track offer.tournamentId; let i = $index) {
              <article class="desk-card" [formGroupName]="i">
                <header>
                  <div>
                    <h3>{{ offer.name }}</h3>
                    <p>
                      {{ money(offer.amountMinor, offer.currency) }} ·
                      {{ offer.participantKind }} · {{ offer.fulfilmentMode }}
                    </p>
                  </div>
                  <p-tag [value]="offer.registrationOpen ? 'open' : 'closed'" />
                </header>
                @if (!offer.registrationOpen) {
                  <p-message severity="warn">This tournament is no longer open.</p-message>
                }
                <label [attr.for]="'display-name-' + offer.slug">Display name</label>
                <input
                  pInputText
                  [id]="'display-name-' + offer.slug"
                  formControlName="displayName"
                />
                <div class="public-name-attestation">
                  <p-checkbox
                    [inputId]="'public-' + offer.slug"
                    formControlName="publicDisplayName"
                    [binary]="true"
                  />
                  <label [attr.for]="'public-' + offer.slug">
                    Show this name publicly. I confirm the contestant consented, or I am authorised
                    to publish it.
                  </label>
                </div>
                @if (needsRoster(offer)) {
                  <label [attr.for]="'roster-' + offer.slug">
                    Roster user IDs (comma-separated; include yourself)
                  </label>
                  <input pInputText [id]="'roster-' + offer.slug" formControlName="rosterUserIds" />
                  <small>Pair and team entries need every member's signed-in account id.</small>
                }
              </article>
            }
          </fieldset>
        }

        @if (actionError()) {
          <p-message severity="error" role="alert">{{ actionError() }}</p-message>
        }
        <button class="button" type="submit" [disabled]="working() || !canSubmit()">
          {{ working() ? 'Submitting…' : 'Sign in and register' }}
        </button>
      </form>
    }
  </main>`,
})
export class EventRegistrationComponent implements OnInit {
  private readonly api = inject(EVENT_API);
  private readonly auth = inject(EVENT_AUTH);
  private readonly route = inject(ActivatedRoute);
  private readonly host = inject(ElementRef);
  private readonly destroyRef = inject(DestroyRef);
  private readonly fb = inject(FormBuilder);

  readonly event = signal<EventProjection | null>(null);
  readonly draft = signal<RegistrationDraft | null>(null);
  readonly receipt = signal<EventRegistration | null>(null);
  readonly selectedSlugs = signal<readonly string[]>([]);
  readonly loading = signal(true);
  readonly working = signal(false);
  readonly error = signal('');
  readonly actionError = signal('');
  readonly selectionError = signal('');
  readonly commandID = signal(newEventCommandID('reg'));

  readonly form = this.fb.group({
    rows: this.fb.array<FormGroup<RowControls>>([]),
  });

  readonly openTournaments = computed(() =>
    (this.event()?.tournaments ?? []).filter(
      (tournament) => tournament.lifecycle === 'published' && tournament.status === 'enrolling',
    ),
  );

  readonly canSubmit = computed(() => {
    const draft = this.draft();
    return (
      !!draft && draft.offers.length > 0 && draft.offers.every((offer) => offer.registrationOpen)
    );
  });

  private eventPath = '';
  /** Row values from localStorage, applied once offers rebuild after restore. */
  private restoredRows: readonly DraftShape['rows'][number][] | null = null;

  ngOnInit() {
    this.eventPath = eventPathFromRoute(this.route);
    this.form.valueChanges.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => this.save());
    void this.load();
  }

  money(amountMinor: number, currency: string) {
    return formatMinorAmount(amountMinor, currency);
  }

  needsRoster(offer: RegistrationOffer) {
    return offer.participantKind === 'pair' || offer.participantKind === 'team-space';
  }

  offerName(tournamentId: string) {
    return (
      this.draft()?.offers.find((offer) => offer.tournamentId === tournamentId)?.name ?? tournamentId
    );
  }

  toggleSlug(slug: string, event: Event) {
    const checked = (event.target as HTMLInputElement).checked;
    const next = new Set(this.selectedSlugs());
    if (checked) next.add(slug);
    else next.delete(slug);
    this.selectedSlugs.set([...next]);
    this.save();
    void this.refreshDraft();
  }

  async load() {
    this.loading.set(true);
    this.error.set('');
    try {
      const event = await this.api.getEvent(this.eventPath);
      this.event.set(event);
      this.restore();
      await this.refreshDraft();
    } catch (e) {
      this.error.set(e instanceof EventApiError ? e.message : 'Registration could not be loaded.');
    } finally {
      this.loading.set(false);
    }
  }

  async submit() {
    this.actionError.set('');
    this.selectionError.set('');
    if (!this.canSubmit() || this.working()) return;
    const draft = this.draft();
    if (!draft) return;
    if (!this.rowsValid(draft)) {
      this.actionError.set('Enter a display name for every selected tournament.');
      this.focusFirstInvalid();
      return;
    }
    this.working.set(true);
    try {
      const session = await this.auth.requireSession();
      const headers = new Headers(session.headers);
      headers.set('Idempotency-Key', this.commandID());
      headers.set('content-type', 'application/json');
      const receipt = await this.api.submitRegistration(
        {
          eventId: draft.eventId,
          expectedEventVersion: draft.eventVersion,
          selections: this.selections(draft, session.subject),
        },
        headers,
      );
      this.receipt.set(receipt);
      this.clear();
    } catch (e) {
      this.actionError.set(
        e instanceof EventApiError
          ? e.message
          : e instanceof Error
            ? e.message
            : 'Registration could not be submitted.',
      );
    } finally {
      this.working.set(false);
    }
  }

  private async refreshDraft() {
    const slugs = this.selectedSlugs();
    if (slugs.length < 1 || slugs.length > MAX_SELECTIONS) {
      this.draft.set(null);
      this.rebuildRows([]);
      this.selectionError.set(
        slugs.length > MAX_SELECTIONS
          ? 'One registration covers at most two tournaments.'
          : 'Choose at least one tournament.',
      );
      return;
    }
    this.selectionError.set('');
    try {
      const draft = await this.api.registrationDraft(this.eventPath, slugs);
      this.draft.set(draft);
      this.rebuildRows(draft.offers);
    } catch (e) {
      this.draft.set(null);
      this.rebuildRows([]);
      this.actionError.set(
        e instanceof EventApiError ? e.message : 'Those tournament offers could not be loaded.',
      );
    }
  }

  private rebuildRows(offers: readonly RegistrationOffer[]) {
    const rows = this.form.controls.rows;
    const previous = new Map(
      rows.controls.map((control) => [control.controls.slug.value, control.getRawValue()] as const),
    );
    const restored = new Map(
      (this.restoredRows ?? []).map((row) => [row.slug, row] as const),
    );
    rows.clear();
    for (const offer of offers) {
      const prior = previous.get(offer.slug) ?? restored.get(offer.slug);
      rows.push(
        this.fb.group({
          slug: this.fb.nonNullable.control(offer.slug),
          tournamentId: this.fb.nonNullable.control(offer.tournamentId),
          displayName: this.fb.nonNullable.control(prior?.displayName ?? '', [
            Validators.required,
            Validators.minLength(1),
            Validators.maxLength(120),
          ]),
          publicDisplayName: this.fb.nonNullable.control(prior?.publicDisplayName ?? false),
          rosterUserIds: this.fb.nonNullable.control(prior?.rosterUserIds ?? ''),
        }),
      );
    }
    this.restoredRows = null;
  }

  private rowsValid(draft: RegistrationDraft): boolean {
    return draft.offers.every((_, index) => {
      const row = this.form.controls.rows.at(index);
      if (!row) return false;
      const name = row.controls.displayName.value.trim();
      if (utf8Length(name) < 1 || utf8Length(name) > 120) return false;
      const offer = draft.offers[index]!;
      if (this.needsRoster(offer) && this.parseRoster(row.controls.rosterUserIds.value).length < 2) {
        return false;
      }
      return true;
    });
  }

  private selections(draft: RegistrationDraft, subject: string): RegistrationSelectionInput[] {
    return draft.offers.map((offer, index) => {
      const row = this.form.controls.rows.at(index)!;
      const roster = this.needsRoster(offer)
        ? this.parseRoster(row.controls.rosterUserIds.value)
        : undefined;
      const handle = row.controls.displayName.value
        .trim()
        .toLowerCase()
        .replace(/[^a-z0-9-]+/g, '-')
        .replace(/^-+|-+$/g, '')
        .slice(0, 48);
      return {
        tournamentId: offer.tournamentId,
        participantId: offer.participantKind === 'individual' ? subject : `team-${handle || 'entry'}`,
        displayName: row.controls.displayName.value.trim(),
        publicDisplayName: row.controls.publicDisplayName.value || undefined,
        ...(roster ? { rosterUserIds: roster } : {}),
        amountMinor: offer.amountMinor,
        currency: offer.currency,
        offerId: offer.offerId,
        offerVersion: offer.offerVersion,
        offerChecksum: offer.offerChecksum,
        ...(offer.chargeBasis ? { chargeBasis: offer.chargeBasis } : {}),
      };
    });
  }

  private parseRoster(source: string): string[] {
    return source
      .split(',')
      .map((part) => part.trim())
      .filter(Boolean);
  }

  private focusFirstInvalid() {
    const root = this.host.nativeElement as HTMLElement;
    const invalid = root.querySelector('input.ng-invalid') as HTMLElement | null;
    invalid?.focus();
  }

  private draftKey() {
    return `${DRAFT_PREFIX}${this.eventPath}`;
  }

  private save() {
    try {
      const payload: DraftShape = {
        commandID: this.commandID(),
        selectedSlugs: this.selectedSlugs(),
        rows: this.form.controls.rows.controls.map((control) => ({
          slug: control.controls.slug.value,
          displayName: control.controls.displayName.value,
          publicDisplayName: control.controls.publicDisplayName.value,
          rosterUserIds: control.controls.rosterUserIds.value,
        })),
      };
      localStorage.setItem(this.draftKey(), JSON.stringify(payload));
    } catch {
      /* best-effort */
    }
  }

  private restore() {
    try {
      const source = localStorage.getItem(this.draftKey());
      if (!source) return;
      const draft = JSON.parse(source) as DraftShape;
      if (draft.commandID) this.commandID.set(draft.commandID);
      this.selectedSlugs.set(draft.selectedSlugs ?? []);
      this.restoredRows = draft.rows ?? null;
    } catch {
      /* ignore corrupt drafts */
    }
  }

  private clear() {
    try {
      localStorage.removeItem(this.draftKey());
    } catch {
      /* ignore */
    }
  }
}

function eventPathFromRoute(route: ActivatedRoute): string {
  const params = route.snapshot.paramMap;
  return [
    params.get('eventSlug'),
    params.get('eventSegment1'),
    params.get('eventSegment2'),
    params.get('eventSegment3'),
    params.get('eventSegment4'),
    params.get('eventSegment5'),
  ]
    .filter((segment): segment is string => !!segment)
    .join('/');
}

/** Public register URL for a published Event canonical path. */
export function eventRegisterPath(canonicalPath: string): string {
  return `${canonicalPath.replace(/\/+$/, '')}/register`;
}
