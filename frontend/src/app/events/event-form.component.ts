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
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { InputNumber } from 'primeng/inputnumber';
import { InputText } from 'primeng/inputtext';
import { Message } from 'primeng/message';
import { Textarea } from 'primeng/textarea';
import { EVENT_API, EventApiError } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { EventCreateDescriptors } from './event-create.resolver';
import {
  CreateEventRequest,
  EventOwnerSpace,
  FulfilmentMode,
  TournamentActivityDescriptor,
} from './event.models';
import { effectiveFulfilmentMode, FULFILMENT_MODE_OPTIONS } from './fulfilment-modes';
import {
  currencyMinorExponent,
  decimalText,
  EVENT_FORMATS,
  majorDecimalToMinor,
  MAX_PARTICIPATION_AMOUNT_MINOR,
  newEventCommandID,
  normalizedTags,
  utf8Length,
} from './event-form-support';
import { SportOption, sportOptions } from './sport-options';

const DRAFT_KEY = 'competios:event-create-draft';
const slug = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const ENTRY_KIND_LABELS: Readonly<Record<string, string>> = {
  individual: 'Individual',
  pair: 'Pair',
  'team-space': 'Team',
};
const trimmedUtf8 = (minimum: number, maximum: number) => (control: AbstractControl) => {
  const length = utf8Length(String(control.value).trim());
  return length >= minimum && length <= maximum ? null : { utf8Length: true };
};
const wholeCapacity = (control: AbstractControl) =>
  Number.isInteger(control.value) ? null : { integer: true };
const notReserved = (...values: readonly string[]) => (control: AbstractControl) =>
  values.includes(String(control.value)) ? { reserved: true } : null;

@Component({
  selector: 'app-event-form',
  imports: [ReactiveFormsModule, RouterLink, InputText, InputNumber, Message, Textarea],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<main class="page-shell event-form">
    <a class="back-link" routerLink="/events">← Events</a>
    <section class="hero">
      <p class="eyebrow">New competition</p>
      <h1>Create a competition</h1>
      <p class="lede">
        Fill the form first. When you press Create competition, Competios asks you to sign in with
        Google — only then is the event created.
      </p>
    </section>

    @if (descriptorsError()) {
      <p-message severity="error" role="alert">{{ descriptorsError() }}</p-message>
    }
    @if (actionError()) {
      <p-message severity="error" role="alert">{{ actionError() }}</p-message>
    }

    <form [formGroup]="form" (ngSubmit)="submit()" novalidate>
      <fieldset>
        <legend>Event details</legend>
        @if (ownerSpaces(); as spaces) {
          @if (spaces.length === 0) {
            <p-message severity="warn" role="alert"
              >No eligible organiser Space is available. Ask a Space owner to enable Competios or
              grant you owner/admin access.</p-message
            >
          } @else if (spaces.length === 1) {
            <p role="status">
              Creating for <strong>{{ spaces[0].title }}</strong
              >.
            </p>
          } @else {
            <label for="owner-space">Organiser Space</label>
            <select id="owner-space" formControlName="ownerSpaceID">
              <option value="" disabled>Choose the Space that owns this event</option>
              @for (space of spaces; track space.spaceID) {
                <option [value]="space.spaceID">{{ space.title }}</option>
              }
            </select>
            @if (showError(form.controls.ownerSpaceID)) {
              <p-message severity="error">Choose an eligible organiser Space.</p-message>
            }
          }
        }
        <label for="event-name">Event name</label>
        <input id="event-name" pInputText formControlName="name" />
        @if (showError(form.controls.name)) {
          <p-message severity="error">Enter 1–120 UTF-8 bytes for the event name.</p-message>
        }
        <label for="event-slug">Event slug</label>
        <input
          id="event-slug"
          pInputText
          formControlName="slug"
          aria-describedby="slug-help"
        />
        <small id="slug-help">Lowercase letters, numbers and hyphens (1–63 characters).</small>
        @if (showError(form.controls.slug)) {
          <p-message severity="error">Enter a canonical lowercase event slug.</p-message>
        }
        <label for="event-description">Description</label>
        <textarea id="event-description" pTextarea formControlName="description" rows="4"></textarea>
        @if (showError(form.controls.description)) {
          <p-message severity="error">Enter 1–4,000 UTF-8 bytes for the description.</p-message>
        }
      </fieldset>

      <fieldset>
        <legend>Classification</legend>
        <div class="choice-row" role="radiogroup" aria-label="Event kind">
          <label class="choice">
            <input type="radio" formControlName="kind" value="sport" />
            Sport event
          </label>
          <label class="choice">
            <input type="radio" formControlName="kind" value="other" />
            Other event
          </label>
        </div>
        @if (form.controls.kind.value === 'sport') {
          <label for="sport">Sport</label>
          <select id="sport" formControlName="sportKey">
            <option value="" disabled>Choose a sport</option>
            @for (sport of sports(); track sport.key) {
              <option [value]="sport.key">{{ sport.label }}</option>
            }
          </select>
          @if (showError(form.controls.sportKey)) {
            <p-message severity="error">Choose a sport.</p-message>
          }
          @if (form.controls.sportKey.value === 'other') {
            <label for="other-sport">Other sport</label>
            <input id="other-sport" pInputText formControlName="otherSport" />
            @if (showError(form.controls.otherSport)) {
              <p-message severity="error">Enter 1–80 UTF-8 bytes for the other sport.</p-message>
            }
          }
        } @else {
          <label for="tags">Tags</label>
          <input
            id="tags"
            pInputText
            formControlName="tags"
            placeholder="board games, community"
          />
          <small>One to sixteen distinct tags, separated by commas.</small>
          @if (showError(form.controls.tags)) {
            <p-message severity="error"
              >Use 1–16 distinct tags, each up to 32 UTF-8 bytes.</p-message
            >
          }
        }
      </fieldset>

      <fieldset formGroupName="primaryTournament">
        <legend>Primary tournament</legend>
        <label for="activity">How results are recorded</label>
        <select id="activity" formControlName="activityKey">
          <option value="" disabled>Choose an activity</option>
          @for (activity of activities(); track activity.key) {
            <option [value]="activity.key">{{ activity.label }}</option>
          }
        </select>
        @if (showError(form.controls.primaryTournament.controls.activityKey)) {
          <p-message severity="error">Choose an activity.</p-message>
        }
        @if (selectedActivity(); as activity) {
          <small>{{ activity.description }}</small>
        }

        <label for="tournament-name">Tournament name</label>
        <input id="tournament-name" pInputText formControlName="name" />
        @if (showError(form.controls.primaryTournament.controls.name)) {
          <p-message severity="error">Enter 1–120 UTF-8 bytes for the Tournament name.</p-message>
        }
        <label for="tournament-slug">Tournament slug</label>
        <input id="tournament-slug" pInputText formControlName="slug" />
        @if (showError(form.controls.primaryTournament.controls.slug)) {
          <p-message severity="error">Enter a canonical lowercase Tournament slug.</p-message>
        }

        <label for="entry-kind">Entry kind</label>
        <select id="entry-kind" formControlName="entryKind">
          <option value="" disabled>Choose entry kind</option>
          @for (kind of entryKindOptions(); track kind.value) {
            <option [value]="kind.value">{{ kind.label }}</option>
          }
        </select>
        @if (showError(form.controls.primaryTournament.controls.entryKind)) {
          <p-message severity="error">Choose an entry kind for this activity.</p-message>
        }

        <label for="format">Format</label>
        <select id="format" formControlName="format">
          <option value="" disabled>Choose a format</option>
          @for (format of formatOptions(); track format.value) {
            <option [value]="format.value" [disabled]="format.disabled">
              {{ format.label }}
              @if (format.disabled) {
                — {{ format.availability }}
              }
            </option>
          }
        </select>
        @if (showError(form.controls.primaryTournament.controls.format)) {
          <p-message severity="error">Choose a supported format for this activity.</p-message>
        }

        <label for="capacity">Capacity</label>
        <p-inputnumber
          inputId="capacity"
          formControlName="capacity"
          [useGrouping]="false"
          [min]="2"
          [max]="256"
          [minFractionDigits]="0"
          [maxFractionDigits]="0"
        />
        @if (showError(form.controls.primaryTournament.controls.capacity)) {
          <p-message severity="error">Capacity must be a whole number from 2 to 256.</p-message>
        }

        <label for="admission">Admission</label>
        <select id="admission" formControlName="admission">
          @for (admission of admissions; track admission) {
            <option [value]="admission">{{ admission }}</option>
          }
        </select>

        <label for="currency">Currency</label>
        <input id="currency" pInputText formControlName="currency" maxlength="3" />
        <label for="price">Price per entry</label>
        <p-inputnumber
          inputId="price"
          formControlName="amountMajor"
          mode="currency"
          [currency]="form.controls.primaryTournament.controls.currency.value"
          locale="en-IE"
          [useGrouping]="false"
          [min]="0"
          [max]="maximumMajor()"
          [minFractionDigits]="currencyExponent() ?? 2"
          [maxFractionDigits]="currencyExponent() ?? 2"
          (onInput)="recordAmount($event)"
        />
        <small>
          Exact submitted value: {{ amountMinor() ?? 'invalid' }} amountMinor using
          {{ currencyExponent() ?? 'invalid' }} currency decimals.
        </small>
        @if (
          showError(form.controls.primaryTournament.controls.amountMajor) ||
          amountMinor() === undefined ||
          (amountMinor() ?? 0) > MAX_PARTICIPATION_AMOUNT_MINOR
        ) {
          <p-message severity="error"
            >Enter a nonnegative per-entry price within the server limit.</p-message
          >
        }
        <label class="choice">
          <input
            type="checkbox"
            [checked]="isFree()"
            (change)="setFree($any($event.target).checked)"
          />
          Explicitly free
        </label>

        <label for="fulfilment">Fulfilment</label>
        <select id="fulfilment" formControlName="fulfilmentMode">
          @for (option of fulfilmentOptions(); track option.value) {
            <option [value]="option.value" [disabled]="option.disabled">{{ option.label }}</option>
          }
        </select>
        @if (paidOffer()) {
          <p-message severity="info"
            >A positive price is always fulfilled through Book Online.</p-message
          >
        }
      </fieldset>

      <div class="form-actions">
        <a class="button button--quiet" routerLink="/events">Cancel</a>
        <button
          class="button"
          type="submit"
          [disabled]="submitting() || !!descriptorsError() || !activities().length"
        >
          {{ submitting() ? 'Signing in…' : 'Create competition' }}
        </button>
      </div>
      <p class="form-footnote">
        You stay unsigned until this button runs. Draft answers stay on this device until creation
        succeeds.
      </p>
    </form>
  </main>`,
})
export class EventFormComponent implements OnInit {
  readonly MAX_PARTICIPATION_AMOUNT_MINOR = MAX_PARTICIPATION_AMOUNT_MINOR;
  private readonly fb = inject(FormBuilder);
  private readonly api = inject(EVENT_API);
  private readonly auth = inject(EVENT_AUTH);
  private readonly router = inject(Router);
  private readonly route = inject(ActivatedRoute);
  private readonly destroyRef = inject(DestroyRef);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private descriptorLoad: Promise<void> = Promise.resolve();

  readonly sports = signal<readonly SportOption[]>([]);
  readonly ownerSpaces = signal<readonly EventOwnerSpace[] | undefined>(undefined);
  readonly activities = signal<readonly TournamentActivityDescriptor[]>([]);
  readonly submitting = signal(false);
  readonly actionError = signal('');
  readonly descriptorsError = signal('');
  readonly amountText = signal('0.00');
  readonly commandID = signal(newEventCommandID('create-event'));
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
  readonly admissions = ['open', 'approval', 'invite-only'] as const;
  readonly form = this.fb.nonNullable.group({
    ownerSpaceID: [''],
    name: ['', [Validators.required, trimmedUtf8(1, 120)]],
    slug: [
      '',
      [Validators.required, Validators.pattern(slug), notReserved('new', 'tournaments')],
    ],
    description: ['', [Validators.required, trimmedUtf8(1, 4000)]],
    kind: this.fb.nonNullable.control<'sport' | 'other'>('sport'),
    sportKey: [''],
    otherSport: [''],
    tags: [''],
    primaryTournament: this.fb.nonNullable.group({
      activityKey: ['', Validators.required],
      name: ['', [Validators.required, trimmedUtf8(1, 120)]],
      slug: [
        '',
        [Validators.required, Validators.pattern(slug), notReserved('tournaments')],
      ],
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
      amountMajor: [0, [Validators.required, Validators.min(0)]],
      fulfilmentMode: this.fb.nonNullable.control<FulfilmentMode>('direct'),
    }),
  });
  readonly isFree = computed(() => this.amountMinor() === 0);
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
  readonly selectedActivity = computed(() =>
    this.activities().find((activity) => activity.key === this.activityKey()),
  );
  readonly entryKindOptions = computed(() =>
    (this.selectedActivity()?.supportedEntryKinds ?? []).map((value) => ({
      value,
      label: ENTRY_KIND_LABELS[value] ?? value,
    })),
  );
  readonly formatOptions = computed(() => {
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
    const tournament = this.form.controls.primaryTournament;
    this.currency.set(tournament.controls.currency.value);
    this.activityKey.set(tournament.controls.activityKey.value);
    const resolved = this.route.snapshot.data['descriptors'] as EventCreateDescriptors | undefined;
    if (resolved?.sports.length && resolved.activities.length) {
      this.applyDescriptors(resolved.sports, resolved.activities);
      this.descriptorLoad = Promise.resolve();
    } else {
      this.descriptorLoad = this.loadDescriptors();
    }
    tournament.controls.currency.valueChanges
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((value) => {
        this.currency.set(value);
        const exponent = currencyMinorExponent(value);
        if (exponent !== undefined)
          this.amountText.set(decimalText(tournament.controls.amountMajor.value, exponent));
        this.configureAmountLimit();
        this.save();
      });
    this.form.valueChanges.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => {
      this.configureClassification();
      this.save();
    });
    this.configureClassification();
    this.configureAmountLimit();
    this.selectedFulfilmentMode.set(tournament.controls.fulfilmentMode.value);
    tournament.controls.fulfilmentMode.valueChanges
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((value) => this.selectedFulfilmentMode.set(value));
    tournament.controls.activityKey.valueChanges
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((value) => {
        this.activityKey.set(value);
        this.configureActivitySelection();
      });
  }

  showError(control: AbstractControl) {
    return control.invalid && (control.touched || this.submitting());
  }

  recordAmount(event: { originalEvent?: Event }): void {
    const target = event.originalEvent?.target as HTMLInputElement | null;
    if (target) this.amountText.set(target.value);
  }

  setFree(free: boolean) {
    const exponent = this.currencyExponent() ?? 2;
    this.amountText.set(decimalText(free ? 0 : 1, exponent));
    this.form.controls.primaryTournament.controls.amountMajor.setValue(free ? 0 : 1);
  }

  async submit() {
    if (this.submitting()) return;
    this.submitting.set(true);
    this.actionError.set('');
    try {
      await this.descriptorLoad;
      this.form.markAllAsTouched();
      this.configureClassification();
      this.configureActivitySelection();
      if (
        this.form.invalid ||
        this.amountMinor() === undefined ||
        this.amountMinor()! > MAX_PARTICIPATION_AMOUNT_MINOR ||
        !this.activitySupportsForm()
      ) {
        this.actionError.set('Correct the highlighted fields and choose a supported format.');
        this.focusFirstInvalid();
        return;
      }
      this.save();
      const headers = await this.auth.requireSignIn();
      const ownerSpaceID = await this.resolveOwnerSpace(headers);
      if (!ownerSpaceID) return;
      const request = this.createRequest(ownerSpaceID);
      headers.set('Idempotency-Key', this.commandID());
      const created = await this.api.createEvent(request, headers);
      this.clear();
      await this.router.navigateByUrl(`${created.canonicalPath}/manage`, { replaceUrl: true });
    } catch (error) {
      this.actionError.set(
        error instanceof EventApiError
          ? error.message
          : error instanceof Error
            ? error.message
            : 'Event creation failed. Your draft is saved.',
      );
    } finally {
      this.submitting.set(false);
    }
  }

  private applyDescriptors(
    sports: readonly SportOption[],
    activities: readonly TournamentActivityDescriptor[],
  ) {
    this.sports.set(sports);
    this.activities.set(activities);
    this.descriptorsError.set('');
    const tournament = this.form.controls.primaryTournament.controls;
    if (!tournament.activityKey.value && activities.length === 1) {
      tournament.activityKey.setValue(activities[0]!.key);
      this.activityKey.set(activities[0]!.key);
    }
    this.configureActivitySelection();
  }

  private async loadDescriptors() {
    try {
      const [sports, activities] = await Promise.all([this.api.sports(), this.api.activities()]);
      this.applyDescriptors(sportOptions(sports), activities);
    } catch {
      this.descriptorsError.set(
        'Sport and activity choices could not be loaded. Refresh the page, or try again shortly — your draft is still saved on this device.',
      );
    }
  }

  private configureClassification() {
    const sport = this.form.controls.kind.value === 'sport';
    const sportKey = this.form.controls.sportKey;
    const other = this.form.controls.otherSport;
    const tags = this.form.controls.tags;
    sportKey.setValidators(sport ? [Validators.required] : []);
    other.setValidators(
      sport && sportKey.value === 'other'
        ? [
            (c) => {
              const length = utf8Length(String(c.value).trim());
              return length >= 1 && length <= 80 ? null : { utf8Length: true };
            },
          ]
        : [],
    );
    tags.setValidators(
      !sport ? [Validators.required, (c) => (normalizedTags(c.value) ? null : { tags: true })] : [],
    );
    sportKey.updateValueAndValidity({ emitEvent: false });
    other.updateValueAndValidity({ emitEvent: false });
    tags.updateValueAndValidity({ emitEvent: false });
  }

  private configureAmountLimit() {
    const amount = this.form.controls.primaryTournament.controls.amountMajor;
    amount.setValidators([
      Validators.required,
      Validators.min(0),
      Validators.max(this.maximumMajor()),
    ]);
    amount.updateValueAndValidity({ emitEvent: false });
  }

  private configureActivitySelection() {
    const activity = this.selectedActivity();
    if (!activity) return;
    const tournament = this.form.controls.primaryTournament;
    if (!activity.supportedEntryKinds.some((kind) => kind === tournament.controls.entryKind.value))
      tournament.controls.entryKind.setValue(activity.supportedEntryKinds[0] ?? '');
    const formats = this.formatOptions();
    const current = tournament.controls.format.value;
    const currentOk = formats.some((format) => format.value === current && !format.disabled);
    if (!currentOk) {
      const first = formats.find((format) => !format.disabled);
      tournament.controls.format.setValue(first?.value ?? '');
    }
  }

  private activitySupportsForm() {
    const activity = this.selectedActivity();
    const tournament = this.form.controls.primaryTournament.controls;
    return Boolean(
      activity &&
        activity.supportedEntryKinds.some((kind) => kind === tournament.entryKind.value) &&
        activity.supportedFormats.includes(tournament.format.value) &&
        this.formatOptions().some(
          (format) => format.value === tournament.format.value && !format.disabled,
        ),
    );
  }

  private async resolveOwnerSpace(headers: Headers): Promise<string | undefined> {
    const spaces = await this.api.eventSpaces(headers);
    this.ownerSpaces.set(spaces);
    const control = this.form.controls.ownerSpaceID;
    control.setValidators([Validators.required]);
    if (!spaces.some((space) => space.spaceID === control.value))
      control.setValue('', { emitEvent: false });
    if (spaces.length === 1) control.setValue(spaces[0]!.spaceID, { emitEvent: false });
    control.updateValueAndValidity({ emitEvent: false });
    if (spaces.length === 0) {
      this.actionError.set('No eligible organiser Space is available for this account.');
      this.save();
      return undefined;
    }
    if (control.invalid) {
      control.markAsTouched();
      this.actionError.set('Choose the organiser Space that owns this event, then create it again.');
      this.save();
      queueMicrotask(() => this.focusFirstInvalid());
      return undefined;
    }
    return control.value;
  }

  private createRequest(ownerSpaceID: string): CreateEventRequest {
    const value = this.form.getRawValue();
    const minor = this.amountMinor()!;
    const primaryTournament: CreateEventRequest['primaryTournament'] = {
      activityKey: value.primaryTournament.activityKey,
      name: value.primaryTournament.name,
      slug: value.primaryTournament.slug,
      entryKind: value.primaryTournament
        .entryKind as CreateEventRequest['primaryTournament']['entryKind'],
      format: value.primaryTournament.format,
      capacity: value.primaryTournament.capacity,
      admission: value.primaryTournament.admission,
      price: {
        amountMinor: minor,
        currency: value.primaryTournament.currency,
        fulfilmentMode: this.fulfilmentMode(),
      },
    };
    const tags = normalizedTags(value.tags);
    return {
      expectedVersion: 0,
      ownerSpaceID,
      name: value.name,
      slug: value.slug,
      description: value.description,
      kind: value.kind,
      ...(value.kind === 'sport'
        ? {
            sportKey: value.sportKey,
            ...(value.sportKey === 'other' ? { otherSport: value.otherSport.trim() } : {}),
          }
        : { tags: tags! }),
      primaryTournament,
    };
  }

  private focusFirstInvalid() {
    const invalid = this.host.nativeElement.querySelector<HTMLElement>(
      'input.ng-invalid, textarea.ng-invalid, select.ng-invalid, p-inputnumber.ng-invalid',
    );
    (invalid?.querySelector<HTMLElement>('input') ?? invalid)?.focus();
  }

  private save() {
    try {
      localStorage.setItem(
        DRAFT_KEY,
        JSON.stringify({
          ...this.form.getRawValue(),
          amountText: this.amountText(),
          commandID: this.commandID(),
        }),
      );
    } catch {
      /* best-effort */
    }
  }

  private restore() {
    try {
      const source = localStorage.getItem(DRAFT_KEY);
      if (!source) return;
      const draft = JSON.parse(source) as { amountText?: string; commandID?: string };
      this.form.patchValue(draft as never);
      this.amountText.set(draft.amountText ?? '0.00');
      if (draft.commandID) this.commandID.set(draft.commandID);
    } catch {
      /* ignore corrupt drafts */
    }
  }

  private clear() {
    try {
      localStorage.removeItem(DRAFT_KEY);
    } catch {
      /* ignore */
    }
  }
}
