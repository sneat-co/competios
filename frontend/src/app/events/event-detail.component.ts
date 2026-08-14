import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  OnInit,
  computed,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { FormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
import { InputNumber } from 'primeng/inputnumber';
import { InputText } from 'primeng/inputtext';
import { Message } from 'primeng/message';
import { Select } from 'primeng/select';
import { Tag } from 'primeng/tag';
import { EVENT_API, EventApiError } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { CreateTournamentRequest, EventProjection } from './event.models';
import {
  currencyMinorExponent,
  decimalText,
  EVENT_FORMATS,
  formatMinorAmount,
  majorDecimalToMinor,
} from './event-form-support';
@Component({
  selector: 'app-event-detail',
  imports: [RouterLink, ReactiveFormsModule, InputNumber, InputText, Message, Select, Tag],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `<main class="page-shell">
    <a class="back-link" routerLink="/events">← Events</a>
    @if (loading()) {
      <p role="status">Loading event…</p>
    } @else if (error()) {
      <p-message severity="error">{{ error() }}</p-message>
    } @else if (event(); as current) {
      <section class="hero">
        <p-tag [value]="current.status" />
        <h1>{{ current.name }}</h1>
        <p class="lede">{{ current.description }}</p>
      </section>
      <section>
        <h2>Tournaments</h2>
        <div class="event-grid">
          @for (t of current.tournaments; track t.id) {
            <article class="event-card">
              <p-tag [value]="t.status" />
              <h3>{{ t.name }}</h3>
              <p>{{ t.format }} · {{ t.entryKind }} · {{ t.capacity }} places</p>
              <p>
                <strong>{{ money(t.offer.amountMinor, t.offer.currency) }}</strong> ·
                {{ t.offer.registrationMode === 'book-online' ? 'Book Online' : 'Direct' }}
              </p>
            </article>
          }
        </div>
      </section>
      @if (current.status !== 'published') {
        <section class="event-actions">
          <h2>Add tournament</h2>
          @if (actionError()) {
            <p-message severity="error">{{ actionError() }}</p-message>
          }
          <form [formGroup]="addForm" (ngSubmit)="addTournament()">
            <label>Name<input pInputText formControlName="name" /></label
            ><label>Slug<input pInputText formControlName="slug" /></label
            ><label>Entry kind<p-select formControlName="entryKind" [options]="entryKinds" /></label
            ><label
              >Format<p-select
                formControlName="format"
                [options]="formats"
                optionLabel="label"
                optionValue="value"
                optionDisabled="disabled"
            /></label>
            @for (f of formats; track f.value) {
              <p-tag
                [value]="f.label + ' — ' + f.availability"
                [severity]="f.disabled ? 'warn' : 'success'"
              />
            }
            <label>Capacity<p-inputnumber formControlName="capacity" [useGrouping]="false" /></label
            ><label>Admission<p-select formControlName="admission" [options]="admissions" /></label
            ><label>Currency<input pInputText formControlName="currency" maxlength="3" /></label
            ><label
              >Price per entry<p-inputnumber
                formControlName="amountMajor"
                mode="currency"
                [currency]="addForm.controls.currency.value"
                locale="en-IE"
                [useGrouping]="false"
                [minFractionDigits]="currencyExponent() ?? 2"
                [maxFractionDigits]="currencyExponent() ?? 2"
                (onInput)="recordAmount($event)" /></label
            ><small
              >{{ amountMinor() ?? 'invalid' }} amountMinor using
              {{ currencyExponent() ?? 'invalid' }} currency decimals.</small
            ><label
              >Fulfilment<p-select formControlName="registrationMode" [options]="modes" /></label
            ><button class="button" type="submit" [disabled]="working()">
              {{ working() ? 'Adding…' : 'Add tournament' }}
            </button>
          </form>
          <button class="button" type="button" (click)="publish()" [disabled]="working()">
            Publish event
          </button>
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
  readonly event = signal<EventProjection | undefined>(undefined);
  readonly loading = signal(true);
  readonly error = signal('');
  readonly actionError = signal('');
  readonly working = signal(false);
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
  readonly addForm = this.fb.nonNullable.group({
    name: ['', Validators.required],
    slug: ['', Validators.required],
    entryKind: 'individual',
    format: 'single-elimination',
    capacity: [8, Validators.min(2)],
    admission: 'open',
    currency: ['EUR', [Validators.required, Validators.pattern(/^[A-Z]{3}$/)]],
    amountMajor: [0, Validators.min(0)],
    registrationMode: 'direct',
  });
  readonly slug = computed(() => this.route.snapshot.paramMap.get('eventSlug') ?? '');
  ngOnInit() {
    this.restore();
    this.currency.set(this.addForm.controls.currency.value);
    void this.load();
    this.addForm.controls.currency.valueChanges
      .pipe(takeUntilDestroyed(this.destroy))
      .subscribe((value) => {
        this.currency.set(value);
        const exponent = currencyMinorExponent(value);
        if (exponent !== undefined)
          this.amountText.set(decimalText(this.addForm.controls.amountMajor.value, exponent));
        this.save();
      });
    this.addForm.valueChanges.pipe(takeUntilDestroyed(this.destroy)).subscribe(() => this.save());
    this.addForm.controls.amountMajor.valueChanges
      .pipe(takeUntilDestroyed(this.destroy))
      .subscribe((v) => {
        if (v > 0)
          this.addForm.controls.registrationMode.setValue('book-online', { emitEvent: false });
      });
  }
  money(a: number, c: string) {
    return formatMinorAmount(a, c);
  }
  recordAmount(event: { originalEvent?: Event }) {
    const target = event.originalEvent?.target as HTMLInputElement | null;
    if (target) this.amountText.set(target.value);
  }
  async load() {
    try {
      this.event.set(await this.api.getEvent(this.slug()));
    } catch (e) {
      this.error.set(e instanceof EventApiError ? e.message : 'Event could not be loaded.');
    } finally {
      this.loading.set(false);
    }
  }
  async addTournament() {
    this.addForm.markAllAsTouched();
    const raw = this.addForm.getRawValue();
    const minor = this.amountMinor();
    if (this.addForm.invalid || minor === undefined || !this.formSupported()) {
      this.actionError.set('Correct the tournament details and choose a supported format.');
      return;
    }
    const request: CreateTournamentRequest = {
      name: raw.name,
      slug: raw.slug,
      entryKind: raw.entryKind as CreateTournamentRequest['entryKind'],
      format: raw.format,
      capacity: raw.capacity,
      admission: raw.admission,
      currency: raw.currency,
      amountMinor: minor,
      registrationMode:
        minor > 0
          ? 'book-online'
          : (raw.registrationMode as CreateTournamentRequest['registrationMode']),
    };
    await this.mutate((h) => this.api.addTournament(this.slug(), request, h), true);
  }
  async publish() {
    await this.mutate((h) => this.api.publishEvent(this.slug(), h), false);
  }
  private formSupported() {
    return EVENT_FORMATS.some((f) => f.value === this.addForm.controls.format.value && !f.disabled);
  }
  private async mutate(action: (h: Headers) => Promise<EventProjection>, clear: boolean) {
    if (this.working()) return;
    this.working.set(true);
    this.actionError.set('');
    this.save();
    try {
      this.event.set(await action(await this.auth.requireSignIn()));
      if (clear) this.clear();
    } catch (e) {
      this.actionError.set(
        e instanceof EventApiError
          ? e.message
          : e instanceof Error
            ? e.message
            : 'Action failed. Your tournament draft is saved.',
      );
    } finally {
      this.working.set(false);
    }
  }
  private key() {
    return `competios:event:${this.slug()}:add-tournament`;
  }
  private save() {
    try {
      localStorage.setItem(
        this.key(),
        JSON.stringify({ ...this.addForm.getRawValue(), amountText: this.amountText() }),
      );
    } catch {}
  }
  private restore() {
    try {
      const value = localStorage.getItem(this.key());
      if (value) {
        const draft = JSON.parse(value) as { amountText?: string };
        this.addForm.patchValue(draft as never);
        this.amountText.set(draft.amountText ?? '0.00');
      }
    } catch {}
  }
  private clear() {
    try {
      localStorage.removeItem(this.key());
    } catch {}
  }
}
