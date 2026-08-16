import { ActivatedRoute, provideRouter, convertToParamMap } from '@angular/router';
import { TestBed } from '@angular/core/testing';
import { sportCatalog } from '@sneat/extension-sportius-contract';
import { describe, expect, it } from 'vitest';
import { EVENT_API, EventApi } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { EventDetailComponent } from './event-detail.component';
import { EventFormComponent } from './event-form.component';
import { routes } from '../app.routes';
const event = {
  slug: 'summer-open',
  canonicalPath: '/events/summer-open',
  name: 'Summer Open',
  description: 'A community event',
  kind: 'other' as const,
  tags: ['board games'],
  status: 'draft',
  version: 1,
  spaceID: 'owner-space',
  eventID: 'event-1',
  tournaments: [],
};
const activities = async () => [
  {
    key: 'organiser-scored',
    label: 'Organiser-scored activity',
    description: 'The organiser records results.',
    supportedEntryKinds: ['individual', 'pair', 'team-space'] as const,
    supportedFormats: ['single-elimination', 'round-robin'],
  },
];
const sports = async () =>
  sportCatalog.map((sport) => ({
    key: sport.id,
    labelKey: sport.labelKey,
    ...(sport.id === 'other' ? { allowsOther: true } : {}),
  }));
const unusedDeskApi = {
  enrollTournament: async () => {
    throw Error('unused');
  },
  lockTournament: async () => {
    throw Error('unused');
  },
  scheduleContest: async () => {
    throw Error('unused');
  },
  confirmSchedule: async () => {
    throw Error('unused');
  },
  recordResult: async () => {
    throw Error('unused');
  },
};
function providers(api: EventApi, auth: { requireSignIn(): Promise<Headers> }) {
  return [
    provideRouter(routes),
    { provide: EVENT_API, useValue: api },
    { provide: EVENT_AUTH, useValue: auth },
    {
      provide: ActivatedRoute,
      useValue: {
        snapshot: {
          paramMap: convertToParamMap({ eventSlug: 'summer-open' }),
          data: { manage: true },
        },
      },
    },
  ];
}
describe('organiser draft recovery', () => {
  it('keeps an add-Tournament draft through cancelled auth and cold recreation without mutation', async () => {
    let calls = 0;
    const api: EventApi = {
  registrationDraft: async () => {
    throw Error('unused');
  },
  submitRegistration: async () => {
    throw Error('unused');
  },
  participantRegistration: async () => {
    throw Error('unused');
  },

      listEvents: async () => [],
      listOrganiserEvents: async () => [],
      eventSpaces: async () => [
        { spaceID: 'owner-space', title: 'Owner Space', spaceType: 'family' },
      ],
      sports: async () => [],
      activities,
      ...unusedDeskApi,
      getEvent: async () => event,
      getTournament: async () => {
        throw Error('unused');
      },
      getOrganiserEvent: async () => event,
      refreshOrganiserEvent: async () => event,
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
    await first.whenStable();
    first.componentInstance.addForm.controls.slug.setValue('tournaments');
    expect(first.componentInstance.addForm.controls.slug.hasError('reserved')).toBe(true);
    first.componentInstance.addForm.patchValue({
      name: 'Pairs',
      slug: 'pairs',
      activityKey: 'organiser-scored',
      entryKind: 'pair',
      format: 'round-robin',
      capacity: 16,
      amountMajor: 25,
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
  registrationDraft: async () => {
    throw Error('unused');
  },
  submitRegistration: async () => {
    throw Error('unused');
  },
  participantRegistration: async () => {
    throw Error('unused');
  },

      listEvents: async () => [],
      listOrganiserEvents: async () => [],
      eventSpaces: async () => [
        { spaceID: 'owner-space', title: 'Owner Space', spaceType: 'family' },
      ],
      sports,
      activities,
      ...unusedDeskApi,
      getEvent: async () => event,
      getTournament: async () => {
        throw Error('unused');
      },
      getOrganiserEvent: async () => event,
      refreshOrganiserEvent: async () => event,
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
    await first.whenStable();
    first.componentInstance.form.controls.slug.setValue('new');
    first.componentInstance.form.controls.primaryTournament.controls.slug.setValue('tournaments');
    expect(first.componentInstance.form.controls.slug.hasError('reserved')).toBe(true);
    expect(
      first.componentInstance.form.controls.primaryTournament.controls.slug.hasError('reserved'),
    ).toBe(true);
    first.componentInstance.form.patchValue({
      name: 'Chess night',
      slug: 'chess-night',
      description: 'Friendly play',
      kind: 'sport',
      sportKey: 'chess',
      primaryTournament: {
        name: 'Main',
        slug: 'main',
        activityKey: 'organiser-scored',
        amountMajor: 0,
      },
    });
    first.componentInstance.amountText.set('0.00');
    await first.componentInstance.submit();
    expect(calls).toBe(0);
    first.destroy();
    accepted = true;
    const restored = TestBed.createComponent(EventFormComponent);
    restored.detectChanges();
    await restored.whenStable();
    expect(restored.componentInstance.form.controls.name.value).toBe('Chess night');
    await restored.componentInstance.submit();
    expect(calls, restored.componentInstance.actionError()).toBe(1);
  });
  it('submits the selected currency minor-unit exponent and the forced fulfilment mode', async () => {
    let submittedAmount: number | undefined;
    let submittedMode: string | undefined;
    const api: EventApi = {
  registrationDraft: async () => {
    throw Error('unused');
  },
  submitRegistration: async () => {
    throw Error('unused');
  },
  participantRegistration: async () => {
    throw Error('unused');
  },

      listEvents: async () => [],
      listOrganiserEvents: async () => [],
      eventSpaces: async () => [
        { spaceID: 'owner-space', title: 'Owner Space', spaceType: 'family' },
      ],
      sports,
      activities,
      ...unusedDeskApi,
      getEvent: async () => event,
      getTournament: async () => {
        throw Error('unused');
      },
      getOrganiserEvent: async () => event,
      refreshOrganiserEvent: async () => event,
      createEvent: async (request) => {
        submittedAmount = request.primaryTournament.price.amountMinor;
        submittedMode = request.primaryTournament.price.fulfilmentMode;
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
    await fixture.whenStable();
    fixture.componentInstance.form.patchValue({
      name: 'Tokyo chess',
      slug: 'tokyo-chess',
      description: 'Friendly play',
      kind: 'sport',
      sportKey: 'chess',
      primaryTournament: {
        name: 'Main',
        slug: 'main',
        activityKey: 'organiser-scored',
        currency: 'JPY',
        amountMajor: 2500,
      },
    });
    fixture.componentInstance.amountText.set('2500');
    expect(fixture.componentInstance.currencyExponent()).toBe(0);
    // The organiser never touched the fulfilment select; a positive price still
    // has to arrive as book-online, which is the only mode the server accepts.
    expect(
      fixture.componentInstance.form.controls.primaryTournament.controls.fulfilmentMode.value,
    ).toBe('direct');
    await fixture.componentInstance.submit();
    expect(submittedAmount, fixture.componentInstance.actionError()).toBe(2500);
    expect(submittedMode).toBe('book-online');
  });
  it('prompts for one of multiple managed Spaces and submits only the selected option', async () => {
    let ownerSpaceID = '';
    const api: EventApi = {
  registrationDraft: async () => {
    throw Error('unused');
  },
  submitRegistration: async () => {
    throw Error('unused');
  },
  participantRegistration: async () => {
    throw Error('unused');
  },

      listEvents: async () => [],
      listOrganiserEvents: async () => [],
      eventSpaces: async () => [
        { spaceID: 'alpha-space', title: 'Alpha', spaceType: 'family' },
        { spaceID: 'beta-space', title: 'Beta', spaceType: 'team' },
      ],
      sports,
      activities,
      ...unusedDeskApi,
      getEvent: async () => event,
      getTournament: async () => {
        throw Error('unused');
      },
      getOrganiserEvent: async () => event,
      refreshOrganiserEvent: async () => event,
      createEvent: async (request) => {
        ownerSpaceID = request.ownerSpaceID;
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
    await fixture.whenStable();
    fixture.componentInstance.form.patchValue({
      name: 'Multiple Spaces',
      slug: 'multiple-spaces',
      description: 'Choose the current authority scope',
      kind: 'sport',
      sportKey: 'chess',
      primaryTournament: {
        name: 'Main',
        slug: 'main',
        activityKey: 'organiser-scored',
        amountMajor: 0,
      },
    });
    fixture.componentInstance.amountText.set('0.00');
    await fixture.componentInstance.submit();
    expect(ownerSpaceID).toBe('');
    expect(
      fixture.componentInstance.ownerSpaces()?.map((space) => space.spaceID),
      fixture.componentInstance.actionError(),
    ).toEqual(['alpha-space', 'beta-space']);
    fixture.componentInstance.form.controls.ownerSpaceID.setValue('beta-space');
    await fixture.componentInstance.submit();
    expect(ownerSpaceID).toBe('beta-space');
  });
});
