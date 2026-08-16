import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { EVENT_API, EventApi } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { EventRegistrationComponent, eventRegisterPath } from './event-registration.component';
import { EventProjection, RegistrationDraft, SubmitRegistrationRequest } from './event.models';

const event: EventProjection = {
  slug: 'summer-open',
  canonicalPath: '/events/summer-open',
  name: 'Summer Open',
  description: 'A community event',
  kind: 'other',
  tags: ['board games'],
  status: 'published',
  version: 3,
  tournaments: [
    {
      slug: 'social',
      canonicalPath: '/events/summer-open/tournaments/social',
      name: 'Social draw',
      activityKey: 'organiser-scored',
      entryKind: 'individual',
      format: 'single-elimination',
      capacity: 8,
      admission: 'open',
      lifecycle: 'published',
      status: 'enrolling',
      version: 2,
      competitionVersion: 3,
      enrolledCount: 0,
      waitlistedCount: 0,
      price: {
        offerID: 'offer-free',
        offerVersion: 1,
        amountMinor: 0,
        currency: 'EUR',
        chargeBasis: 'per_entry',
        offerChecksum: 'sha256:free',
        fulfilmentMode: 'direct',
      },
    },
  ],
};

const draft: RegistrationDraft = {
  eventId: 'evt-summer',
  eventVersion: 3,
  canonicalPath: '/events/summer-open',
  offers: [
    {
      tournamentId: 'trn-social',
      slug: 'social',
      name: 'Social draw',
      participantKind: 'individual',
      fulfilmentMode: 'direct',
      amountMinor: 0,
      currency: 'EUR',
      offerId: 'offer-free',
      offerVersion: 1,
      offerChecksum: 'sha256:free',
      chargeBasis: 'per_entry',
      tournamentVersion: 2,
      registrationOpen: true,
    },
  ],
};

describe('participant registration form', () => {
  afterEach(() => {
    TestBed.resetTestingModule();
    localStorage.clear();
  });

  it('builds register URLs beside the Event canonical path', () => {
    expect(eventRegisterPath('/events/summer-open')).toBe('/events/summer-open/register');
    expect(eventRegisterPath('/events/a/b/')).toBe('/events/a/b/register');
  });

  it('loads offers after a tournament is selected and submits after sign-in', async () => {
    let submitted: unknown;
    const api = {
      getEvent: async () => event,
      registrationDraft: async (_path: string, slugs: readonly string[]) => {
        expect(slugs).toEqual(['social']);
        return draft;
      },
      submitRegistration: async (request: SubmitRegistrationRequest, headers: Headers) => {
        submitted = { request, key: headers.get('Idempotency-Key') };
        return {
          registrationId: 'reg-1',
          eventId: 'evt-summer',
          eventVersion: 3,
          complete: true,
          succeeded: true,
          children: [
            {
              tournamentId: 'trn-social',
              status: 'succeeded',
              phase: 'enrolled',
              amountMinor: 0,
              currency: 'EUR',
              fulfilmentMode: 'direct',
            },
          ],
        };
      },
    } as unknown as EventApi;

    await TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: EVENT_API, useValue: api },
        {
          provide: EVENT_AUTH,
          useValue: {
            requireSignIn: async () => new Headers(),
            requireSession: async () => ({
              headers: new Headers({ Authorization: 'Bearer x' }),
              subject: 'acc-participant',
            }),
          },
        },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: {
              paramMap: convertToParamMap({ eventSlug: 'summer-open' }),
              data: {},
            },
          },
        },
      ],
    }).compileComponents();

    const fixture = TestBed.createComponent(EventRegistrationComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    expect(fixture.componentInstance.openTournaments().length).toBe(1);

    fixture.componentInstance.toggleSlug('social', {
      target: { checked: true },
    } as unknown as Event);
    await fixture.whenStable();
    expect(fixture.componentInstance.draft()?.offers[0]?.offerId).toBe('offer-free');

    fixture.componentInstance.form.controls.rows.at(0)!.controls.displayName.setValue('Alex');
    await fixture.componentInstance.submit();
    expect(submitted).toMatchObject({
      request: {
        eventId: 'evt-summer',
        selections: [{ participantId: 'acc-participant', displayName: 'Alex' }],
      },
    });
    expect(fixture.componentInstance.receipt()?.registrationId).toBe('reg-1');
  });

  it('restores selected tournaments and display names from localStorage', async () => {
    localStorage.setItem(
      'competios:event-registration-draft:summer-open',
      JSON.stringify({
        commandID: 'reg-restored',
        selectedSlugs: ['social'],
        rows: [
          {
            slug: 'social',
            displayName: 'Draft Name',
            publicDisplayName: true,
            rosterUserIds: '',
          },
        ],
      }),
    );

    const api = {
      getEvent: async () => event,
      registrationDraft: async () => draft,
      submitRegistration: async () => {
        throw new Error('not used');
      },
    } as unknown as EventApi;

    await TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: EVENT_API, useValue: api },
        {
          provide: EVENT_AUTH,
          useValue: {
            requireSignIn: async () => new Headers(),
            requireSession: async () => ({
              headers: new Headers(),
              subject: 'acc-participant',
            }),
          },
        },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: {
              paramMap: convertToParamMap({ eventSlug: 'summer-open' }),
              data: {},
            },
          },
        },
      ],
    }).compileComponents();

    const fixture = TestBed.createComponent(EventRegistrationComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    await vi.waitFor(() => {
      expect(fixture.componentInstance.loading()).toBe(false);
      expect(fixture.componentInstance.draft()?.offers).toHaveLength(1);
    });

    expect(fixture.componentInstance.selectedSlugs()).toEqual(['social']);
    expect(fixture.componentInstance.commandID()).toBe('reg-restored');
    expect(fixture.componentInstance.form.controls.rows.at(0)!.controls.displayName.value).toBe(
      'Draft Name',
    );
  });
});
