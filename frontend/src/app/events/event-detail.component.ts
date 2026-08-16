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
import { AbstractControl, FormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { Checkbox } from 'primeng/checkbox';
import { InputNumber } from 'primeng/inputnumber';
import { InputText } from 'primeng/inputtext';
import { Message } from 'primeng/message';
import { Select } from 'primeng/select';
import { Tag } from 'primeng/tag';
import { EVENT_API, EventApiError } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import {
  AddTournamentRequest,
  EventManageProjection,
  EventProjection,
  FulfilmentMode,
  TournamentActivityDescriptor,
  TournamentManageProjection,
} from './event.models';
import { effectiveFulfilmentMode, FULFILMENT_MODE_OPTIONS } from './fulfilment-modes';
import { eventRegisterPath } from './event-registration.component';
import {
  currencyMinorExponent,
  decimalText,
  EVENT_FORMATS,
  formatMinorAmount,
  majorDecimalToMinor,
  MAX_PARTICIPATION_AMOUNT_MINOR,
  newEventCommandID,
  utf8Length,
} from './event-form-support';

const slugPattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const trimmedUtf8 = (minimum: number, maximum: number) => (control: AbstractControl) => {
  const length = utf8Length(String(control.value).trim());
  return length >= minimum && length <= maximum ? null : { utf8Length: true };
};
const wholeCapacity = (control: AbstractControl) =>
  Number.isInteger(control.value) ? null : { integer: true };
const notReservedTournamentSlug = (control: AbstractControl) =>
  String(control.value) === 'tournaments' ? { reserved: true } : null;

@Component({
  selector: 'app-event-detail',
  imports: [
    RouterLink,
    ReactiveFormsModule,
    Checkbox,
    InputNumber,
    InputText,
    Message,
    Select,
    Tag,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<main class="page-shell">
    <a class="back-link" routerLink="/events">← Events</a>
    @if (loading()) {
      <p role="status">Loading event…</p>
    } @else if (error()) {
      <p-message severity="error" role="alert">{{ error() }}</p-message>
    } @else if (current(); as event) {
      <section class="hero">
        <p-tag [value]="event.status" />
        <h1>{{ event.name }}</h1>
        <p class="lede">{{ event.description }}</p>
        @if (manage()) {
          <p class="public-link">
            Public link:
            <a [routerLink]="event.canonicalPath">{{ event.canonicalPath }}</a>
          </p>
        }
      </section>

      <section>
        <h2>Tournaments</h2>
        <div class="event-grid">
          @for (tournament of event.tournaments; track tournament.canonicalPath) {
            <article class="event-card">
              <p-tag [value]="tournament.lifecycle" />
              <h3>
                @if (tournament.lifecycle === 'published') {
                  <a [routerLink]="tournament.canonicalPath">{{ tournament.name }}</a>
                } @else {
                  {{ tournament.name }}
                }
              </h3>
              <p>
                {{ tournament.format }} · {{ tournament.entryKind }} ·
                {{ tournament.capacity ? tournament.capacity + ' places' : 'open capacity' }}
              </p>
              <p>
                <strong>{{ money(tournament.price.amountMinor, tournament.price.currency) }}</strong>
                per entry · {{ fulfilmentLabel(tournament.price.fulfilmentMode) }}
              </p>
              <p>
                {{ tournament.enrolledCount }} enrolled
                @if (tournament.waitlistedCount) {
                  · {{ tournament.waitlistedCount }} waitlisted
                }
              </p>
              @if (!manage() && tournament.lifecycle === 'published' && tournament.status === 'enrolling') {
                <a class="button" [routerLink]="registerPath()">Register</a>
              }
            </article>
          }
        </div>
      </section>

      @if (manage() && organiserEvent(); as managed) {
        <section class="event-actions organiser-desk" aria-labelledby="desk-heading">
          <div>
            <p class="eyebrow">Organiser desk</p>
            <h2 id="desk-heading">Run the tournament</h2>
            <p>Every action is fenced to the Competition version shown on this page.</p>
          </div>
          @if (actionError()) {
            <p-message severity="error" role="alert">{{ actionError() }}</p-message>
          }
          @if (actionMessage()) {
            <p-message severity="success" role="status">{{ actionMessage() }}</p-message>
          }

          @for (tournament of managed.tournaments; track tournament.tournamentID) {
            <article class="desk-card">
              <header>
                <div>
                  <h3>{{ tournament.name }}</h3>
                  <p>Competition version {{ tournament.competitionVersion }}</p>
                </div>
                <p-tag [value]="tournament.status" />
              </header>

              @if (tournament.champion) {
                <p><strong>Champion: {{ tournament.champion }}</strong></p>
              }

              @if (tournament.status === 'enrolling') {
                <form
                  class="desk-enrolment"
                  [formGroup]="enrollForm"
                  (ngSubmit)="enroll(tournament)"
                >
                  <label>
                    {{ tournament.entryKind === 'team-space' ? 'Team name' : 'Contestant name' }}
                    <input pInputText formControlName="displayName" />
                  </label>
                  <div class="public-name-attestation">
                    <p-checkbox
                      inputId="public-display-name-{{ tournament.tournamentID }}"
                      formControlName="publicDisplayName"
                      [binary]="true"
                    />
                    <label for="public-display-name-{{ tournament.tournamentID }}">
                      Show this name publicly. I confirm the contestant consented, or I am
                      authorised to publish it.
                    </label>
                    <small> If unchecked, anonymous pages use a stable Contestant N label. </small>
                  </div>
                  <button class="button" type="submit" [disabled]="working()">
                    Add to tournament
                  </button>
                </form>
              }

              @if (tournament.entries.length) {
                <ol class="entry-list">
                  @for (entry of tournament.entries; track entry.entryID) {
                    <li>
                      {{ entry.displayName }}
                      <small>
                        {{
                          entry.publicDisplayName
                            ? 'Public name approved'
                            : 'Anonymous on public pages'
                        }}
                      </small>
                    </li>
                  }
                </ol>
              } @else {
                <p>No contestants enrolled yet.</p>
              }

              @if (tournament.status === 'enrolling' && tournament.entries.length >= 2) {
                <button
                  class="button button--quiet"
                  type="button"
                  (click)="lock(tournament)"
                  [disabled]="working()"
                >
                  Generate bracket and lock enrollment
                </button>
              }

              @if (tournament.contests.length) {
                <div class="contest-list" aria-label="Tournament contests">
                  @for (contest of tournament.contests; track contest.contestID) {
                    <article class="contest-row">
                      <div>
                        <strong>Round {{ contest.round }}, match {{ contest.position }}</strong>
                        <span>{{ contest.status }}</span>
                        @if (contest.entryIDs?.length) {
                          <small>{{
                            contestantNames(tournament, contest.entryIDs!).join(' vs ')
                          }}</small>
                        }
                      </div>
                      @if (
                        contest.status === 'ready' && contest.schedulingStatus === 'not-requested'
                      ) {
                        <button
                          class="button button--quiet"
                          type="button"
                          (click)="schedule(tournament, contest.contestID)"
                          [disabled]="working()"
                        >
                          Schedule
                        </button>
                      } @else if (
                        contest.status === 'ready' && contest.schedulingStatus === 'negotiating'
                      ) {
                        <button
                          class="button button--quiet"
                          type="button"
                          (click)="confirm(tournament, contest.contestID)"
                          [disabled]="working()"
                        >
                          Confirm time
                        </button>
                      } @else if (
                        contest.status === 'ready' &&
                        contest.schedulingStatus === 'confirmed' &&
                        contest.entryIDs?.length === 2
                      ) {
                        <button
                          class="button"
                          type="button"
                          (click)="
                            recordFirstWinner(tournament, contest.contestID, contest.entryIDs!)
                          "
                          [disabled]="working()"
                        >
                          Record first as winner
                        </button>
                      }
                    </article>
                  }
                </div>
              }
            </article>
          }
        </section>

        <section class="event-actions">
          <h2>Add another tournament</h2>
          <form [formGroup]="addForm" (ngSubmit)="addTournament()">
            <label
              >Activity<p-select
                formControlName="activityKey"
                [options]="activities().slice()"
                optionLabel="label"
                optionValue="key"
            /></label>
            <label>Name<input pInputText formControlName="name" /></label>
            <label>Slug<input pInputText formControlName="slug" /></label>
            <label
              >Entry kind<p-select formControlName="entryKind" [options]="entryKinds()"
            /></label>
            <label
              >Format<p-select
                formControlName="format"
                [options]="formats()"
                optionLabel="label"
                optionValue="value"
                optionDisabled="disabled"
            /></label>
            <label
              >Capacity<p-inputnumber
                formControlName="capacity"
                [useGrouping]="false"
                [min]="2"
                [max]="256"
                [minFractionDigits]="0"
                [maxFractionDigits]="0"
            /></label>
            <label>Admission<p-select formControlName="admission" [options]="admissions" /></label>
            <label>Currency<input pInputText formControlName="currency" maxlength="3" /></label>
            <label
              >Price per entry<p-inputnumber
                formControlName="amountMajor"
                mode="currency"
                [currency]="addForm.controls.currency.value"
                locale="en-IE"
                [useGrouping]="false"
                [min]="0"
                [max]="maximumMajor()"
                [minFractionDigits]="currencyExponent() ?? 2"
                [maxFractionDigits]="currencyExponent() ?? 2"
                (onInput)="recordAmount($event)"
            /></label>
            <label
              >Fulfilment<p-select
                formControlName="fulfilmentMode"
                [options]="fulfilmentOptions()"
                optionLabel="label"
                optionValue="value"
                optionDisabled="disabled"
            /></label>
            @if (paidOffer()) {
              <p-message severity="info"
                >A positive price is always fulfilled through Book Online.</p-message
              >
            }
            <button class="button" type="submit" [disabled]="working()">Add tournament</button>
          </form>
          @if (hasUnpublishedTournaments()) {
            <button class="button" type="button" (click)="publish()" [disabled]="working()">
              Publish event and tournaments
            </button>
          }
        </section>
      }
    }
  </main>`,
})
export class EventDetailComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  private readonly api = inject(EVENT_API);
  private readonly auth = inject(EVENT_AUTH);
  private readonly fb = inject(FormBuilder);
  private readonly destroy = inject(DestroyRef);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);

  readonly publicEvent = signal<EventProjection | undefined>(undefined);
  readonly organiserEvent = signal<EventManageProjection | undefined>(undefined);
  readonly current = computed<EventProjection | undefined>(
    () => this.organiserEvent() ?? this.publicEvent(),
  );
  readonly hasUnpublishedTournaments = computed(() => {
    const event = this.organiserEvent();
    return Boolean(
      event &&
      (event.status !== 'published' ||
        event.tournaments.some((tournament) => tournament.lifecycle !== 'published')),
    );
  });
  readonly activities = signal<readonly TournamentActivityDescriptor[]>([]);
  readonly loading = signal(true);
  readonly error = signal('');
  readonly actionError = signal('');
  readonly actionMessage = signal('');
  readonly working = signal(false);
  readonly amountText = signal('0.00');
  readonly commandID = signal(newEventCommandID('add-tournament'));
  readonly publishCommandID = signal(newEventCommandID('publish-event'));
  readonly entryCommandID = signal(newEventCommandID('enroll'));
  readonly manualEntryID = signal(newEventCommandID('entry'));
  readonly currency = signal('EUR');
  readonly activityKey = signal('');
  readonly currencyExponent = computed(() => currencyMinorExponent(this.currency()));
  readonly maximumMajor = computed(() => {
    const exponent = this.currencyExponent();
    return exponent === undefined ? 0 : MAX_PARTICIPATION_AMOUNT_MINOR / 10 ** exponent;
  });
  readonly amountMinor = computed(() => {
    const exponent = this.currencyExponent();
    return exponent === undefined ? undefined : majorDecimalToMinor(this.amountText(), exponent);
  });
  readonly admissions = ['open', 'approval', 'invite-only'];

  readonly enrollForm = this.fb.nonNullable.group({
    displayName: ['', [Validators.required, trimmedUtf8(1, 120)]],
    publicDisplayName: false,
  });

  readonly addForm = this.fb.nonNullable.group({
    activityKey: ['', Validators.required],
    name: ['', [Validators.required, trimmedUtf8(1, 120)]],
    slug: ['', [Validators.required, Validators.pattern(slugPattern), notReservedTournamentSlug]],
    entryKind: ['', Validators.required],
    format: ['', Validators.required],
    capacity: [8, [Validators.required, Validators.min(2), Validators.max(256), wholeCapacity]],
    admission: 'open',
    currency: [
      'EUR',
      [
        Validators.required,
        Validators.pattern(/^[A-Z]{3}$/),
        (control: AbstractControl) =>
          currencyMinorExponent(String(control.value)) === undefined
            ? { unsupportedCurrency: true }
            : null,
      ],
    ],
    amountMajor: [0, Validators.min(0)],
    fulfilmentMode: this.fb.nonNullable.control<FulfilmentMode>('direct'),
  });

  readonly selectedFulfilmentMode = signal<FulfilmentMode>('direct');
  readonly paidOffer = computed(() => (this.amountMinor() ?? 0) > 0);
  readonly fulfilmentMode = computed(() =>
    effectiveFulfilmentMode(this.selectedFulfilmentMode(), this.amountMinor() ?? 0),
  );
  readonly fulfilmentOptions = computed(() =>
    FULFILMENT_MODE_OPTIONS.map((option) => ({
      value: option.value,
      label: option.label,
      disabled: option.freeOnly && this.paidOffer(),
    })),
  );

  readonly eventPath = computed(() =>
    [
      'eventSlug',
      'eventSegment1',
      'eventSegment2',
      'eventSegment3',
      'eventSegment4',
      'eventSegment5',
    ]
      .map((name) => this.route.snapshot.paramMap.get(name))
      .filter((segment): segment is string => Boolean(segment))
      .join('/'),
  );
  readonly manage = computed(() => this.route.snapshot.data?.['manage'] === true);
  readonly selectedActivity = computed(() =>
    this.activities().find((activity) => activity.key === this.activityKey()),
  );
  readonly entryKinds = computed(
    () => this.selectedActivity()?.supportedEntryKinds.slice() ?? ([] as string[]),
  );
  readonly formats = computed(() => {
    const supported = new Set(this.selectedActivity()?.supportedFormats ?? []);
    return EVENT_FORMATS.map((format) => ({
      ...format,
      disabled: format.disabled || !supported.has(format.value),
      availability:
        !format.disabled && !supported.has(format.value)
          ? ('unavailable for this activity' as const)
          : format.availability,
    }));
  });

  ngOnInit() {
    this.restore();
    this.currency.set(this.addForm.controls.currency.value);
    this.activityKey.set(this.addForm.controls.activityKey.value);
    if (this.manage()) void this.loadActivities();
    void this.load();
    this.addForm.controls.currency.valueChanges
      .pipe(takeUntilDestroyed(this.destroy))
      .subscribe((value) => {
        this.currency.set(value);
        const exponent = currencyMinorExponent(value);
        if (exponent !== undefined)
          this.amountText.set(decimalText(this.addForm.controls.amountMajor.value, exponent));
        this.configureAmountLimit();
        this.save();
      });
    this.configureAmountLimit();
    this.addForm.controls.activityKey.valueChanges
      .pipe(takeUntilDestroyed(this.destroy))
      .subscribe((value) => {
        this.activityKey.set(value);
        this.configureActivitySelection();
      });
    this.selectedFulfilmentMode.set(this.addForm.controls.fulfilmentMode.value);
    this.addForm.controls.fulfilmentMode.valueChanges
      .pipe(takeUntilDestroyed(this.destroy))
      .subscribe((value) => this.selectedFulfilmentMode.set(value));
    this.addForm.valueChanges.pipe(takeUntilDestroyed(this.destroy)).subscribe(() => this.save());
  }

  fulfilmentLabel(mode: FulfilmentMode) {
    return (
      FULFILMENT_MODE_OPTIONS.find((option) => option.value === mode)?.label ?? String(mode)
    );
  }

  private async loadActivities() {
    try {
      this.activities.set(await this.api.activities());
      this.configureActivitySelection();
    } catch {
      this.actionError.set('Activity choices are unavailable. Your draft is still safe.');
    }
  }

  money(amountMinor: number, currency: string) {
    return formatMinorAmount(amountMinor, currency);
  }

  registerPath() {
    const event = this.current();
    return event ? eventRegisterPath(event.canonicalPath) : '/events';
  }

  recordAmount(event: { originalEvent?: Event }) {
    const target = event.originalEvent?.target as HTMLInputElement | null;
    if (target) this.amountText.set(target.value);
  }

  contestantNames(tournament: TournamentManageProjection, entryIDs: readonly string[]) {
    const names = new Map(tournament.entries.map((entry) => [entry.entryID, entry.displayName]));
    return entryIDs.map((entryID) => names.get(entryID) ?? entryID);
  }

  async load() {
    this.loading.set(true);
    this.error.set('');
    try {
      if (this.manage()) {
        this.organiserEvent.set(
          await this.api.getOrganiserEvent(this.eventPath(), await this.auth.requireSignIn()),
        );
      } else {
        this.publicEvent.set(await this.api.getEvent(this.eventPath()));
      }
    } catch (error) {
      this.error.set(error instanceof EventApiError ? error.message : 'Event could not be loaded.');
    } finally {
      this.loading.set(false);
    }
  }

  async enroll(tournament: TournamentManageProjection) {
    this.enrollForm.markAllAsTouched();
    if (this.enrollForm.invalid) {
      this.focusFirstInvalid();
      return;
    }
    const entryID = this.manualEntryID();
    await this.mutateTournament(tournament, this.entryCommandID(), (event, headers) =>
      this.api.enrollTournament(
        event,
        tournament,
        {
          expectedCompetitionVersion: tournament.competitionVersion,
          entryID,
          participantID: entryID,
          displayName: this.enrollForm.controls.displayName.value.trim(),
          publicDisplayName: this.enrollForm.controls.publicDisplayName.value,
        },
        headers,
      ),
    );
    if (!this.actionError()) {
      this.enrollForm.reset();
      this.entryCommandID.set(newEventCommandID('enroll'));
      this.manualEntryID.set(newEventCommandID('entry'));
      this.actionMessage.set('Contestant enrolled.');
    }
  }

  async lock(tournament: TournamentManageProjection) {
    await this.mutateTournament(tournament, newEventCommandID('lock'), (event, headers) =>
      this.api.lockTournament(
        event,
        tournament,
        {
          expectedCompetitionVersion: tournament.competitionVersion,
          policy: 'admin',
          adminOrder: tournament.entries.map((entry) => entry.entryID),
        },
        headers,
      ),
    );
    if (!this.actionError()) this.actionMessage.set('Bracket generated and enrollment locked.');
  }

  async schedule(tournament: TournamentManageProjection, contestID: string) {
    const windowStartsAt = new Date(Date.now() + 5 * 60_000);
    await this.mutateTournament(tournament, newEventCommandID('schedule'), (event, headers) =>
      this.api.scheduleContest(
        event,
        tournament,
        contestID,
        {
          expectedCompetitionVersion: tournament.competitionVersion,
          windowStartsAt: windowStartsAt.toISOString(),
          windowEndsAt: new Date(windowStartsAt.getTime() + 2 * 60 * 60_000).toISOString(),
          deadlineAt: new Date(windowStartsAt.getTime() + 60 * 60_000).toISOString(),
        },
        headers,
      ),
    );
    if (!this.actionError()) this.actionMessage.set('Scheduling request created.');
  }

  async confirm(tournament: TournamentManageProjection, contestID: string) {
    await this.mutateTournament(tournament, newEventCommandID('confirm'), (event, headers) =>
      this.api.confirmSchedule(
        event,
        tournament,
        contestID,
        {
          expectedCompetitionVersion: tournament.competitionVersion,
          startsAt: new Date(Date.now() + 35 * 60_000).toISOString(),
        },
        headers,
      ),
    );
    if (!this.actionError()) this.actionMessage.set('Match time confirmed.');
  }

  async recordFirstWinner(
    tournament: TournamentManageProjection,
    contestID: string,
    entryIDs: readonly string[],
  ) {
    await this.mutateTournament(tournament, newEventCommandID('result'), (event, headers) =>
      this.api.recordResult(
        event,
        tournament,
        contestID,
        {
          expectedCompetitionVersion: tournament.competitionVersion,
          resultID: newEventCommandID('result-receipt'),
          placements: [
            { entryID: entryIDs[0], rank: 1, status: 'finished' },
            { entryID: entryIDs[1], rank: 2, status: 'finished' },
          ],
        },
        headers,
      ),
    );
    if (!this.actionError()) this.actionMessage.set('Result recorded and bracket advanced.');
  }

  async addTournament() {
    this.save();
    const event = this.organiserEvent();
    if (!event) return;
    this.addForm.markAllAsTouched();
    const raw = this.addForm.getRawValue();
    const amountMinor = this.amountMinor();
    if (
      this.addForm.invalid ||
      amountMinor === undefined ||
      amountMinor > MAX_PARTICIPATION_AMOUNT_MINOR ||
      !this.formSupported()
    ) {
      this.actionError.set('Correct the tournament details and choose a supported format.');
      this.focusFirstInvalid();
      return;
    }
    const request: AddTournamentRequest = {
      expectedEventVersion: event.version,
      activityKey: raw.activityKey,
      name: raw.name,
      slug: raw.slug,
      entryKind: raw.entryKind as AddTournamentRequest['entryKind'],
      format: raw.format,
      capacity: raw.capacity,
      admission: raw.admission,
      price: {
        amountMinor,
        currency: raw.currency,
        fulfilmentMode: this.fulfilmentMode(),
      },
    };
    await this.mutateEvent(this.commandID(), (headers) =>
      this.api.addTournament(event, request, headers),
    );
    if (!this.actionError()) {
      this.clear();
      this.commandID.set(newEventCommandID('add-tournament'));
      this.actionMessage.set('Tournament added.');
    }
  }

  async publish() {
    const event = this.organiserEvent();
    if (!event) return;
    await this.mutateEvent(this.publishCommandID(), (headers) =>
      this.api.publishEvent(event, headers),
    );
    if (!this.actionError()) this.actionMessage.set('Event published. The public link is live.');
  }

  private async mutateEvent(
    commandID: string,
    action: (headers: Headers) => Promise<EventManageProjection>,
  ) {
    if (this.working()) return;
    this.working.set(true);
    this.actionError.set('');
    this.actionMessage.set('');
    this.save();
    try {
      const headers = await this.auth.requireSignIn();
      headers.set('Idempotency-Key', commandID);
      this.organiserEvent.set(await action(headers));
    } catch (error) {
      this.setActionError(error);
    } finally {
      this.working.set(false);
    }
  }

  private async mutateTournament(
    tournament: TournamentManageProjection,
    commandID: string,
    action: (event: EventManageProjection, headers: Headers) => Promise<TournamentManageProjection>,
  ) {
    const event = this.organiserEvent();
    if (!event || this.working()) return;
    this.working.set(true);
    this.actionError.set('');
    this.actionMessage.set('');
    try {
      const headers = await this.auth.requireSignIn();
      headers.set('Idempotency-Key', commandID);
      const updated = await action(event, headers);
      this.organiserEvent.set({
        ...event,
        tournaments: event.tournaments.map((candidate) =>
          candidate.tournamentID === tournament.tournamentID ? updated : candidate,
        ),
      });
    } catch (error) {
      this.setActionError(error);
    } finally {
      this.working.set(false);
    }
  }

  private setActionError(error: unknown) {
    this.actionError.set(
      error instanceof EventApiError
        ? error.message
        : error instanceof Error
          ? error.message
          : 'Action failed. Refresh the organiser desk and try again.',
    );
  }

  private formSupported() {
    const activity = this.selectedActivity();
    return Boolean(
      activity &&
      activity.supportedEntryKinds.some((kind) => kind === this.addForm.controls.entryKind.value) &&
      activity.supportedFormats.includes(this.addForm.controls.format.value) &&
      this.formats().some(
        (format) => format.value === this.addForm.controls.format.value && !format.disabled,
      ),
    );
  }

  private configureAmountLimit() {
    this.addForm.controls.amountMajor.setValidators([
      Validators.required,
      Validators.min(0),
      Validators.max(this.maximumMajor()),
    ]);
    this.addForm.controls.amountMajor.updateValueAndValidity({ emitEvent: false });
  }

  private configureActivitySelection() {
    const activity = this.selectedActivity();
    if (!activity) return;
    if (
      !activity.supportedEntryKinds.some((kind) => kind === this.addForm.controls.entryKind.value)
    )
      this.addForm.controls.entryKind.setValue(activity.supportedEntryKinds[0] ?? '');
    if (!activity.supportedFormats.includes(this.addForm.controls.format.value))
      this.addForm.controls.format.setValue(activity.supportedFormats[0] ?? '');
  }

  private focusFirstInvalid() {
    const invalid = this.host.nativeElement.querySelector<HTMLElement>(
      'input.ng-invalid, p-select.ng-invalid, p-inputnumber.ng-invalid',
    );
    (invalid?.querySelector<HTMLElement>('input, [role="combobox"], button') ?? invalid)?.focus();
  }

  private key() {
    return `competios:event:${this.eventPath()}:add-tournament`;
  }

  private save() {
    try {
      localStorage.setItem(
        this.key(),
        JSON.stringify({
          ...this.addForm.getRawValue(),
          amountText: this.amountText(),
          commandID: this.commandID(),
        }),
      );
    } catch {}
  }

  private restore() {
    try {
      const value = localStorage.getItem(this.key());
      if (value) {
        const draft = JSON.parse(value) as { amountText?: string; commandID?: string };
        this.addForm.patchValue(draft as never);
        this.amountText.set(draft.amountText ?? '0.00');
        if (draft.commandID) this.commandID.set(draft.commandID);
      }
    } catch {}
  }

  private clear() {
    try {
      localStorage.removeItem(this.key());
    } catch {}
  }
}
