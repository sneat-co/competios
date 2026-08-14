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
import { FormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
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
import { CreateEventRequest, SportDescriptor } from './event.models';
import {
  currencyMinorExponent,
  decimalText,
  EVENT_FORMATS,
  majorDecimalToMinor,
  normalizedTags,
  utf8Length,
} from './event-form-support';
const DRAFT_KEY = 'competios:event-create-draft';
const slug = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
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
      <p class="eyebrow">New event</p>
      <h1>Create an event</h1>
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
        <label for="event-name">Event name</label
        ><input id="event-name" pInputText formControlName="name" />
        @if (invalid('name')) {
          <p-message severity="error">Enter an event name.</p-message>
        }
        <label for="event-slug">Event slug</label
        ><input
          id="event-slug"
          pInputText
          formControlName="slug"
          aria-describedby="slug-help"
        /><small id="slug-help">Lowercase letters, numbers and hyphens.</small
        ><label for="event-description">Description</label
        ><textarea
          id="event-description"
          pTextarea
          formControlName="description"
          rows="4"
        ></textarea>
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
        <label for="tournament-name">Tournament name</label
        ><input id="tournament-name" pInputText formControlName="name" /><label
          for="tournament-slug"
          >Tournament slug</label
        ><input id="tournament-slug" pInputText formControlName="slug" /><label for="entry-kind"
          >Entry kind</label
        ><p-select inputId="entry-kind" formControlName="entryKind" [options]="entryKinds" /><label
          for="format"
          >Format</label
        ><p-select
          inputId="format"
          formControlName="format"
          [options]="formats"
          optionLabel="label"
          optionValue="value"
          optionDisabled="disabled"
        />
        @for (format of formats; track format.value) {
          <p-tag
            [value]="format.label + ' — ' + format.availability"
            [severity]="format.disabled ? 'warn' : 'success'"
          />
        }
        <label for="capacity">Capacity</label
        ><p-inputnumber inputId="capacity" formControlName="capacity" [useGrouping]="false" /><label
          for="admission"
          >Admission</label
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
          [minFractionDigits]="currencyExponent() ?? 2"
          [maxFractionDigits]="currencyExponent() ?? 2"
          (onInput)="recordAmount($event)"
        /><small
          >Exact submitted value: {{ amountMinor() ?? 'invalid' }} amountMinor using
          {{ currencyExponent() ?? 'invalid' }} currency decimals.</small
        ><label
          ><input
            type="checkbox"
            [checked]="isFree()"
            (change)="setFree($any($event.target).checked)"
          />
          Explicitly free</label
        ><label for="fulfilment">Fulfilment</label
        ><p-select inputId="fulfilment" formControlName="registrationMode" [options]="modes" />
        @if (!isFree()) {
          <p-message severity="info">Paid entry uses Book Online.</p-message>
        }
      </fieldset>
      <div class="form-actions">
        <a class="button button--quiet" routerLink="/events">Cancel</a
        ><button class="button" type="submit" [disabled]="submitting()">
          {{ submitting() ? 'Creating…' : 'Create event' }}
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
  readonly sports = signal<readonly SportDescriptor[]>([]);
  readonly sportsLoading = signal(true);
  readonly submitting = signal(false);
  readonly error = signal('');
  readonly amountText = signal('0.00');
  readonly currency = signal('EUR');
  readonly currencyExponent = computed(() => currencyMinorExponent(this.currency()));
  readonly amountMinor = computed(() => {
    const exponent = this.currencyExponent();
    return exponent === undefined ? undefined : majorDecimalToMinor(this.amountText(), exponent);
  });
  readonly entryKinds = ['individual', 'pair', 'team'];
  readonly formats = EVENT_FORMATS;
  readonly admissions = ['open', 'approval', 'invite-only'];
  readonly modes = ['direct', 'book-online'];
  readonly form = this.fb.nonNullable.group({
    name: ['', Validators.required],
    slug: ['', [Validators.required, Validators.pattern(slug)]],
    description: ['', Validators.required],
    kind: this.fb.nonNullable.control<'sport' | 'other'>('sport'),
    sportKey: [''],
    otherSport: [''],
    tags: [''],
    primaryTournament: this.fb.nonNullable.group({
      name: ['', Validators.required],
      slug: ['', [Validators.required, Validators.pattern(slug)]],
      entryKind: 'individual',
      format: 'single-elimination',
      capacity: [8, [Validators.required, Validators.min(2)]],
      admission: 'open',
      currency: ['EUR', [Validators.required, Validators.pattern(/^[A-Z]{3}$/)]],
      amountMajor: [0, [Validators.required, Validators.min(0)]],
      registrationMode: 'direct',
    }),
  });
  readonly isFree = computed(() => this.amountMinor() === 0);
  ngOnInit() {
    this.restore();
    const tournament = this.form.controls.primaryTournament;
    this.currency.set(tournament.controls.currency.value);
    void this.loadSports();
    tournament.controls.currency.valueChanges
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((value) => {
        this.currency.set(value);
        const exponent = currencyMinorExponent(value);
        if (exponent !== undefined)
          this.amountText.set(decimalText(tournament.controls.amountMajor.value, exponent));
        this.save();
      });
    this.form.valueChanges.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => {
      this.configureClassification();
      this.save();
    });
    this.configureClassification();
    tournament.controls.amountMajor.valueChanges
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((value) => {
        if (value > 0)
          tournament.controls.registrationMode.setValue('book-online', { emitEvent: false });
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
    if (!free)
      this.form.controls.primaryTournament.controls.registrationMode.setValue('book-online');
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
  async loadSports() {
    try {
      this.sports.set(await this.api.sports());
    } catch {
      this.error.set('Sport choices are unavailable. Your draft is still safe.');
    } finally {
      this.sportsLoading.set(false);
    }
  }
  async submit() {
    if (this.submitting()) return;
    this.form.markAllAsTouched();
    const first = this.host.nativeElement.querySelector<HTMLElement>(
      'input.ng-invalid, textarea.ng-invalid',
    );
    if (
      this.form.invalid ||
      this.amountMinor() === undefined ||
      !EVENT_FORMATS.some(
        (f) =>
          f.value === this.form.controls.primaryTournament.controls.format.value && !f.disabled,
      )
    ) {
      this.error.set('Correct the highlighted fields and choose a supported format.');
      first?.focus();
      return;
    }
    const value = this.form.getRawValue();
    const minor = this.amountMinor()!;
    const primaryTournament: CreateEventRequest['primaryTournament'] = {
      name: value.primaryTournament.name,
      slug: value.primaryTournament.slug,
      entryKind: value.primaryTournament
        .entryKind as CreateEventRequest['primaryTournament']['entryKind'],
      format: value.primaryTournament.format,
      capacity: value.primaryTournament.capacity,
      admission: value.primaryTournament.admission,
      currency: value.primaryTournament.currency,
      amountMinor: minor,
      registrationMode:
        minor > 0
          ? 'book-online'
          : (value.primaryTournament
              .registrationMode as CreateEventRequest['primaryTournament']['registrationMode']),
    };
    const tags = normalizedTags(value.tags);
    const request: CreateEventRequest = {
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
    this.save();
    this.submitting.set(true);
    this.error.set('');
    try {
      const created = await this.api.createEvent(request, await this.auth.requireSignIn());
      this.clear();
      await this.router.navigate(['/events', created.slug], { replaceUrl: true });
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
  private save() {
    try {
      localStorage.setItem(
        DRAFT_KEY,
        JSON.stringify({ ...this.form.getRawValue(), amountText: this.amountText() }),
      );
    } catch {}
  }
  private restore() {
    try {
      const source = localStorage.getItem(DRAFT_KEY);
      if (!source) return;
      const draft = JSON.parse(source) as { amountText?: string };
      this.form.patchValue(draft as never);
      this.amountText.set(draft.amountText ?? '0.00');
    } catch {}
  }
  private clear() {
    try {
      localStorage.removeItem(DRAFT_KEY);
    } catch {}
  }
}
