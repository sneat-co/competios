import { ActivatedRoute, provideRouter, convertToParamMap } from '@angular/router';
import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { EVENT_API, EventApi } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { EventDetailComponent } from './event-detail.component';
import { EventFormComponent } from './event-form.component';
import { routes } from '../app.routes';
const event = {
  id: 'event-1',
  slug: 'summer-open',
  name: 'Summer Open',
  description: 'A community event',
  kind: 'other' as const,
  tags: ['board games'],
  status: 'draft',
  tournaments: [],
};
function providers(api: EventApi, auth: { requireSignIn(): Promise<Headers> }) {
  return [
    provideRouter(routes),
    { provide: EVENT_API, useValue: api },
    { provide: EVENT_AUTH, useValue: auth },
    {
      provide: ActivatedRoute,
      useValue: { snapshot: { paramMap: convertToParamMap({ eventSlug: 'summer-open' }) } },
    },
  ];
}
describe('organiser draft recovery', () => {
  it('keeps an add-Tournament draft through cancelled auth and cold recreation without mutation', async () => {
    let calls = 0;
    const api: EventApi = {
      listEvents: async () => [],
      sports: async () => [],
      getEvent: async () => event,
      createEvent: async () => event,
      addTournament: async () => {
        calls++;
        return event;
      },
      publishEvent: async () => event,
    };
    await TestBed.configureTestingModule({
      providers: providers(api, {
        requireSignIn: async () => {
          throw new Error('Sign-in cancelled');
        },
      }),
    }).compileComponents();
    const first = TestBed.createComponent(EventDetailComponent);
    first.detectChanges();
    await Promise.resolve();
    first.componentInstance.addForm.patchValue({
      name: 'Pairs',
      slug: 'pairs',
      entryKind: 'pair',
      format: 'round-robin',
      capacity: 16,
      amountMajor: 25,
      registrationMode: 'book-online',
    });
    first.componentInstance.amountText.set('25.00');
    await first.componentInstance.addTournament();
    expect(calls).toBe(0);
    first.destroy();
    const restored = TestBed.createComponent(EventDetailComponent);
    restored.detectChanges();
    expect(restored.componentInstance.addForm.getRawValue()).toMatchObject({
      name: 'Pairs',
      slug: 'pairs',
      entryKind: 'pair',
      format: 'round-robin',
      capacity: 16,
      amountMajor: 25,
    });
    expect(restored.componentInstance.amountText()).toBe('25.00');
  });
  it('preserves Event draft after cancelled auth and later submits it once', async () => {
    let accepted = false,
      calls = 0;
    const api: EventApi = {
      listEvents: async () => [],
      sports: async () => [{ key: 'chess', label: 'Chess' }],
      getEvent: async () => event,
      createEvent: async (request) => {
        calls++;
        return { ...event, slug: request.slug };
      },
      addTournament: async () => event,
      publishEvent: async () => event,
    };
    await TestBed.configureTestingModule({
      providers: providers(api, {
        requireSignIn: async () => {
          if (!accepted) throw new Error('Sign-in cancelled');
          return new Headers();
        },
      }),
    }).compileComponents();
    const first = TestBed.createComponent(EventFormComponent);
    first.detectChanges();
    first.componentInstance.form.patchValue({
      name: 'Chess night',
      slug: 'chess-night',
      description: 'Friendly play',
      kind: 'sport',
      sportKey: 'chess',
      primaryTournament: { name: 'Main', slug: 'main', amountMajor: 0 },
    });
    first.componentInstance.amountText.set('0.00');
    await first.componentInstance.submit();
    expect(calls).toBe(0);
    first.destroy();
    accepted = true;
    const restored = TestBed.createComponent(EventFormComponent);
    restored.detectChanges();
    expect(restored.componentInstance.form.controls.name.value).toBe('Chess night');
    await restored.componentInstance.submit();
    expect(calls).toBe(1);
  });
  it('submits the selected currency minor-unit exponent', async () => {
    let submittedAmount: number | undefined;
    const api: EventApi = {
      listEvents: async () => [],
      sports: async () => [{ key: 'chess', label: 'Chess' }],
      getEvent: async () => event,
      createEvent: async (request) => {
        submittedAmount = request.primaryTournament.amountMinor;
        return { ...event, slug: request.slug };
      },
      addTournament: async () => event,
      publishEvent: async () => event,
    };
    await TestBed.configureTestingModule({
      providers: providers(api, { requireSignIn: async () => new Headers() }),
    }).compileComponents();
    const fixture = TestBed.createComponent(EventFormComponent);
    fixture.detectChanges();
    fixture.componentInstance.form.patchValue({
      name: 'Tokyo chess',
      slug: 'tokyo-chess',
      description: 'Friendly play',
      kind: 'sport',
      sportKey: 'chess',
      primaryTournament: {
        name: 'Main',
        slug: 'main',
        currency: 'JPY',
        amountMajor: 2500,
      },
    });
    fixture.componentInstance.amountText.set('2500');
    expect(fixture.componentInstance.currencyExponent()).toBe(0);
    await fixture.componentInstance.submit();
    expect(submittedAmount).toBe(2500);
  });
});
