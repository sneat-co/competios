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
import { Router, RouterLink } from '@angular/router';
import { InputText } from 'primeng/inputtext';
import { InputNumber } from 'primeng/inputnumber';
import { Message } from 'primeng/message';
import { RadioButton } from 'primeng/radiobutton';
import { Select } from 'primeng/select';
import { Tag } from 'primeng/tag';
import { Textarea } from 'primeng/textarea';
import { EVENT_API, EventApiError } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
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
  imports: [
    ReactiveFormsModule,
    RouterLink,
    InputText,
    InputNumber,
    Message,
    RadioButton,
    Select,
    Tag,
    Textarea,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<main class="page-shell">
    <a class="back-link" routerLink="/events">← Events</a>
    <section class="hero">
      <p class="eyebrow">New competition</p>
      <h1>Create a competition</h1>
      <p class="lede">Fill everything in first. Sign-in happens only when you create it.</p>
    </section>
    @if (sportsLoading()) {
      <p role="status">Loading sport choices…</p>
    }
    @if (error()) {
      <p-message severity="error" role="alert">{{ error() }}</p-message>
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
            <label for="owner-space">Organiser Space</label
            ><p-select
              inputId="owner-space"
              formControlName="ownerSpaceID"
              [options]="spaces.slice()"
              optionLabel="title"
              optionValue="spaceID"
              placeholder="Choose the Space that owns this event"
            />
            @if (form.controls.ownerSpaceID.invalid) {
              <p-message severity="error">Choose an eligible organiser Space.</p-message>
            }
          }
        }
        <label for="event-name">Event name</label
        ><input id="event-name" pInputText formControlName="name" />
        @if (invalid('name')) {
          <p-message severity="error">Enter 1–120 UTF-8 bytes for the event name.</p-message>
        }
        <label for="event-slug">Event slug</label
        ><input
          id="event-slug"
          pInputText
          formControlName="slug"
          aria-describedby="slug-help"
        /><small id="slug-help">Lowercase letters, numbers and hyphens (1–63 characters).</small>
        @if (form.controls.slug.invalid && (form.controls.slug.touched || submitting())) {
          <p-message severity="error">Enter a canonical lowercase event slug.</p-message>
        }
        <label for="event-description">Description</label
        ><textarea
          id="event-description"
          pTextarea
          formControlName="description"
          rows="4"
        ></textarea>
        @if (
          form.controls.description.invalid && (form.controls.description.touched || submitting())
        ) {
          <p-message severity="error">Enter 1–4,000 UTF-8 bytes for the description.</p-message>
        }
      </fieldset>
      <fieldset>
        <legend>Classification</legend>
        <p-radiobutton
          name="kind"
          value="sport"
          formControlName="kind"
          inputId="kind-sport"
        /><label for="kind-sport">Sport event</label
        ><p-radiobutton
          name="kind"
          value="other"
          formControlName="kind"
          inputId="kind-other"
        /><label for="kind-other">Other event</label>
        @if (form.controls.kind.value === 'sport') {
          <label for="sport">Sport</label
          ><p-select
            inputId="sport"
            formControlName="sportKey"
            [options]="sports().slice()"
            optionLabel="label"
            optionValue="key"
            placeholder="Choose a sport"
          />
          @if (form.controls.sportKey.invalid && submitting()) {
            <p-message severity="error">Choose a Sportius sport descriptor.</p-message>
          }
          @if (form.controls.sportKey.value === 'other') {
            <label for="other-sport">Other sport</label
            ><input id="other-sport" pInputText formControlName="otherSport" />
            @if (invalid('otherSport')) {
              <p-message severity="error">Enter 1–80 UTF-8 bytes for the other sport.</p-message>
            }
          }
        } @else {
          <label for="tags">Tags</label
          ><input
            id="tags"
            pInputText
            formControlName="tags"
            placeholder="board games, community"
          /><small>One to sixteen distinct tags, separated by commas.</small>
          @if (invalid('tags')) {
            <p-message severity="error"
              >Use 1–16 distinct tags, each up to 32 UTF-8 bytes.</p-message
            >
          }
        }
      </fieldset>
      <fieldset formGroupName="primaryTournament">
        <legend>Primary tournament</legend>
        <label for="activity">Activity</label
        ><p-select
          inputId="activity"
          formControlName="activityKey"
          [options]="activities().slice()"
          optionLabel="label"
          optionValue="key"
          placeholder="Choose how results are recorded"
        />
        @if (form.controls.primaryTournament.controls.activityKey.invalid && submitting()) {
          <p-message severity="error">Choose an activity.</p-message>
        }
        @if (selectedActivity(); as activity) {
          <small>{{ activity.description }}</small>
        }
        <label for="tournament-name">Tournament name</label
        ><input id="tournament-name" pInputText formControlName="name" />
        @if (form.controls.primaryTournament.controls.name.invalid && submitting()) {
          <p-message severity="error">Enter 1–120 UTF-8 bytes for the Tournament name.</p-message>
        }
        <label for="tournament-slug">Tournament slug</label
        ><input id="tournament-slug" pInputText formControlName="slug" />
        @if (form.controls.primaryTournament.controls.slug.invalid && submitting()) {
          <p-message severity="error">Enter a canonical lowercase Tournament slug.</p-message>
        }
        <label for="entry-kind">Entry kind</label
        ><p-select
          inputId="entry-kind"
          formControlName="entryKind"
          [options]="entryKinds()"
        /><label for="format">Format</label
        ><p-select
          inputId="format"
          formControlName="format"
          [options]="formats()"
          optionLabel="label"
          optionValue="value"
          optionDisabled="disabled"
        />
        @for (format of formats(); track format.value) {
          <p-tag
            [value]="format.label + ' — ' + format.availability"
            [severity]="format.disabled ? 'warn' : 'success'"
          />
        }
        <label for="capacity">Capacity</label
        ><p-inputnumber
          inputId="capacity"
          formControlName="capacity"
          [useGrouping]="false"
          [min]="2"
          [max]="256"
          [minFractionDigits]="0"
          [maxFractionDigits]="0"
        />
        @if (form.controls.primaryTournament.controls.capacity.invalid && submitting()) {
          <p-message severity="error">Capacity must be a whole number from 2 to 256.</p-message>
        }
        <label for="admission">Admission</label
        ><p-select inputId="admission" formControlName="admission" [options]="admissions" /><label
          for="currency"
          >Currency</label
        ><input id="currency" pInputText formControlName="currency" maxlength="3" /><label
          for="price"
          >Price per entry</label
        ><p-inputnumber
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
        /><small
          >Exact submitted value: {{ amountMinor() ?? 'invalid' }} amountMinor using
          {{ currencyExponent() ?? 'invalid' }} currency decimals.</small
        >
        @if (
          form.controls.primaryTournament.controls.amountMajor.invalid ||
          amountMinor() === undefined ||
          (amountMinor() ?? 0) > 1000000000000
        ) {
          <p-message severity="error"
            >Enter a nonnegative per-entry price within the server limit.</p-message
          >
        }
        <label
          ><input
            type="checkbox"
            [checked]="isFree()"
            (change)="setFree($any($event.target).checked)"
          />
          Explicitly free</label>
        <label for="fulfilment">Fulfilment</label
        ><p-select
          inputId="fulfilment"
          formControlName="fulfilmentMode"
          [options]="fulfilmentOptions()"
          optionLabel="label"
          optionValue="value"
          optionDisabled="disabled"
        />
        @if (paidOffer()) {
          <p-message severity="info"
            >A positive price is always fulfilled through Book Online.</p-message
          >
        }
      </fieldset>
      <div class="form-actions">
        <a class="button button--quiet" routerLink="/events">Cancel</a
        ><button class="button" type="submit" [disabled]="submitting()">
          {{ submitting() ? 'Creating…' : 'Create competition' }}
        </button>
      </div>
    </form>
  </main>`,
})
export class EventFormComponent implements OnInit {
  private readonly fb = inject(FormBuilder);
  private readonly api = inject(EVENT_API);
  private readonly auth = inject(EVENT_AUTH);
  private readonly router = inject(Router);
  private readonly destroyRef = inject(DestroyRef);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private descriptorLoad?: Promise<void>;
  readonly sports = signal<readonly SportOption[]>([]);
  readonly ownerSpaces = signal<readonly EventOwnerSpace[] | undefined>(undefined);
  readonly activities = signal<readonly TournamentActivityDescriptor[]>([]);
  readonly sportsLoading = signal(true);
  readonly submitting = signal(false);
  readonly error = signal('');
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
  readonly admissions = ['open', 'approval', 'invite-only'];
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
    const tournament = this.form.controls.primaryTournament;
    this.currency.set(tournament.controls.currency.value);
    this.activityKey.set(tournament.controls.activityKey.value);
    this.descriptorLoad = this.loadDescriptors();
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
  recordAmount(event: { originalEvent?: Event }): void {
    const target = event.originalEvent?.target as HTMLInputElement | null;
    if (target) this.amountText.set(target.value);
  }
  invalid(name: 'name' | 'otherSport' | 'tags') {
    const c = this.form.controls[name];
    return c.invalid && (c.touched || this.submitting());
  }
  setFree(free: boolean) {
    const exponent = this.currencyExponent() ?? 2;
    this.amountText.set(decimalText(free ? 0 : 1, exponent));
    this.form.controls.primaryTournament.controls.amountMajor.setValue(free ? 0 : 1);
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
    if (!activity.supportedFormats.includes(tournament.controls.format.value))
      tournament.controls.format.setValue(activity.supportedFormats[0] ?? '');
  }
  async loadDescriptors() {
    try {
      const [sports, activities] = await Promise.all([this.api.sports(), this.api.activities()]);
      this.sports.set(sportOptions(sports));
      this.activities.set(activities);
      this.configureActivitySelection();
    } catch {
      this.error.set('Event choices are unavailable. Your draft is still safe.');
    } finally {
      this.sportsLoading.set(false);
    }
  }
  async submit() {
    if (this.submitting()) return;
    this.submitting.set(true);
    try {
      await this.descriptorLoad;
      this.form.markAllAsTouched();
      if (
        this.form.invalid ||
        this.amountMinor() === undefined ||
        this.amountMinor()! > MAX_PARTICIPATION_AMOUNT_MINOR ||
        !this.activitySupportsForm()
      ) {
        this.error.set('Correct the highlighted fields and choose a supported format.');
        this.focusFirstInvalid();
        return;
      }
      this.save();
      this.error.set('');
      const headers = await this.auth.requireSignIn();
      const ownerSpaceID = await this.resolveOwnerSpace(headers);
      if (!ownerSpaceID) return;
      const request = this.createRequest(ownerSpaceID);
      headers.set('Idempotency-Key', this.commandID());
      const created = await this.api.createEvent(request, headers);
      this.clear();
      await this.router.navigateByUrl(`${created.canonicalPath}/manage`, { replaceUrl: true });
    } catch (error) {
      this.error.set(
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
  private activitySupportsForm() {
    const activity = this.selectedActivity();
    const tournament = this.form.controls.primaryTournament.controls;
    return Boolean(
      activity &&
      activity.supportedEntryKinds.some((kind) => kind === tournament.entryKind.value) &&
      activity.supportedFormats.includes(tournament.format.value) &&
      this.formats().some((format) => format.value === tournament.format.value && !format.disabled),
    );
  }
  private async resolveOwnerSpace(headers: Headers): Promise<string | undefined> {
    const spaces = await this.api.eventSpaces(headers);
    this.ownerSpaces.set(spaces);
    const control = this.form.controls.ownerSpaceID;
    control.setValidators([Validators.required]);
    if (!spaces.some((space) => space.spaceID === control.value))
      control.setValue('', { emitEvent: false });
    if (spaces.length === 1) control.setValue(spaces[0].spaceID, { emitEvent: false });
    control.updateValueAndValidity({ emitEvent: false });
    if (spaces.length === 0) {
      this.error.set('No eligible organiser Space is available for this account.');
      this.save();
      return undefined;
    }
    if (control.invalid) {
      control.markAsTouched();
      this.error.set('Choose the organiser Space that owns this event, then create it again.');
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
      'input.ng-invalid, textarea.ng-invalid, p-select.ng-invalid, p-inputnumber.ng-invalid',
    );
    (invalid?.querySelector<HTMLElement>('input, [role="combobox"], button') ?? invalid)?.focus();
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
    } catch {}
  }
  private restore() {
    try {
      const source = localStorage.getItem(DRAFT_KEY);
      if (!source) return;
      const draft = JSON.parse(source) as { amountText?: string; commandID?: string };
      this.form.patchValue(draft as never);
      this.amountText.set(draft.amountText ?? '0.00');
      if (draft.commandID) this.commandID.set(draft.commandID);
    } catch {}
  }
  private clear() {
    try {
      localStorage.removeItem(DRAFT_KEY);
    } catch {}
  }
}
