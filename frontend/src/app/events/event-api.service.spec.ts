import { provideHttpClient, withFetch } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { REQUEST_CONTEXT, TransferState, makeStateKey } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  EVENT_API,
  EVENT_ENDPOINTS,
  EventSsrRequestContext,
  HttpEventApi,
  PublicEventApi,
} from './event-api.service';
import { EventManageProjection, EventProjection } from './event.models';

const event: EventProjection = {
  slug: 'summer-games',
  canonicalPath: '/events/summer-games',
  name: 'Summer Games',
  description: 'A public Event projection.',
  kind: 'other',
  tags: ['community'],
  status: 'published',
  version: 2,
  tournaments: [],
};

function publicApi(listEvents = vi.fn(async () => [event])): PublicEventApi {
  return {
    listEvents,
    sports: async () => [],
    activities: async () => [],
    getEvent: async () => event,
    getTournament: async () => {
      throw new Error('unused');
    },
    registrationDraft: async () => {
      throw new Error('unused');
    },
  };
}

function segment(value: string): string {
  return btoa(value).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/u, '');
}

describe('context-backed Event API hydration', () => {
  afterEach(() => TestBed.resetTestingModule());

  it('uses the Worker request context during SSR and writes TransferState without HTTP', async () => {
    const listEvents = vi.fn(async () => [event]);
    const context: EventSsrRequestContext = { eventApi: publicApi(listEvents) };
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(withFetch()),
        provideHttpClientTesting(),
        { provide: REQUEST_CONTEXT, useValue: context },
      ],
    });
    const api = TestBed.inject(EVENT_API);
    const http = TestBed.inject(HttpTestingController);

    await expect(api.listEvents()).resolves.toEqual([event]);
    expect(listEvents).toHaveBeenCalledOnce();
    http.expectNone(EVENT_ENDPOINTS.publicEvents);
    expect(TestBed.inject(TransferState).toJson()).toContain('Summer Games');
  });

  it('consumes transferred public data once during hydration without a duplicate fetch', async () => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(withFetch()), provideHttpClientTesting()],
    });
    const transferState = TestBed.inject(TransferState);
    transferState.set(makeStateKey<readonly EventProjection[]>('competios.event.list:'), [event]);
    const api = TestBed.inject(EVENT_API);
    const http = TestBed.inject(HttpTestingController);

    await expect(api.listEvents()).resolves.toEqual([event]);
    http.expectNone(EVENT_ENDPOINTS.publicEvents);
    expect(transferState.isEmpty).toBe(true);
  });
});

describe('protected Event and Tournament desk endpoints', () => {
  afterEach(() => TestBed.resetTestingModule());

  const tournament = {
    slug: 'main',
    canonicalPath: '/events/chess-raiders/2026/winter/tournaments/main',
    name: 'Main',
    activityKey: 'organiser-scored',
    entryKind: 'individual' as const,
    format: 'single-elimination',
    capacity: 8,
    admission: 'open',
    lifecycle: 'draft',
    status: 'enrolling',
    version: 3,
    competitionVersion: 7,
    enrolledCount: 0,
    waitlistedCount: 0,
    price: {
      offerID: 'offer-1',
      offerVersion: 1,
      amountMinor: 2500,
      currency: 'EUR',
      chargeBasis: 'per_entry',
      offerChecksum: 'sha256:abc',
      fulfilmentMode: 'book-online' as const,
    },
    tournamentID: 'trn/opaque',
    competitionID: 'competition-secret',
    entries: [],
    waitlist: [],
    contests: [],
  } as const;
  const managed: EventManageProjection = {
    slug: 'winter',
    canonicalPath: '/events/chess-raiders/2026/winter',
    name: 'Chess Raiders Winter Cup',
    kind: 'sport',
    sport: 'chess',
    status: 'draft',
    version: 4,
    spaceID: 'space/opaque',
    eventID: 'evt/opaque',
    primaryTournamentId: 'trn/opaque',
    tournaments: [tournament],
  };
  const eventUrl = `${EVENT_ENDPOINTS.organiserEvents}/${segment('evt/opaque')}`;
  const tournamentUrl = `${eventUrl}/tournaments/${segment('trn/opaque')}`;

  function setup() {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(withFetch()), provideHttpClientTesting()],
    });
    return {
      api: TestBed.inject(HttpEventApi),
      http: TestBed.inject(HttpTestingController),
    };
  }

  it('reloads a cold manage URL through its canonical path without exposing opaque IDs', async () => {
    const { api, http } = setup();
    const headers = new Headers({ Authorization: 'Bearer organiser' });
    const response = api.getOrganiserEvent('chess-raiders/2026/winter', headers);
    const encoded = segment('/events/chess-raiders/2026/winter');
    const request = http.expectOne(`${EVENT_ENDPOINTS.organiserEventPaths}/${encoded}`);
    expect(request.request.headers.get('Authorization')).toBe('Bearer organiser');
    expect(request.request.url).not.toContain(managed.eventID);
    request.flush(managed);
    await expect(response).resolves.toEqual(managed);
  });

  it('reads a known Event back by its own opaque Event ID, never by Space', async () => {
    const { api, http } = setup();
    const response = api.refreshOrganiserEvent(
      managed,
      new Headers({ Authorization: 'Bearer organiser' }),
    );
    const request = http.expectOne(eventUrl);
    expect(request.request.method).toBe('GET');
    expect(request.request.url).not.toContain(segment(managed.spaceID));
    request.flush(managed);
    await expect(response).resolves.toEqual(managed);
  });

  it('adds a Tournament with a flat body fenced on the Event version', async () => {
    const { api, http } = setup();
    const headers = new Headers({
      Authorization: 'Bearer organiser',
      'Idempotency-Key': 'add-tournament-command',
    });
    const body = {
      expectedEventVersion: 4,
      name: 'Doubles',
      slug: 'doubles',
      activityKey: 'organiser-scored',
      entryKind: 'pair' as const,
      format: 'round-robin',
      capacity: 8,
      admission: 'open',
      price: { amountMinor: 2500, currency: 'EUR', fulfilmentMode: 'book-online' as const },
    };
    const response = api.addTournament(managed, body, headers);
    const request = http.expectOne(`${eventUrl}/tournaments`);
    expect(request.request.method).toBe('POST');
    expect(request.request.body).toEqual(body);
    expect(request.request.headers.get('Idempotency-Key')).toBe('add-tournament-command');
    request.flush(managed);
    await expect(response).resolves.toEqual(managed);
  });

  it('publishes with the Event fence and Tournament versions keyed by Tournament ID', async () => {
    const { api, http } = setup();
    const response = api.publishEvent(
      managed,
      new Headers({ 'Idempotency-Key': 'publish-command' }),
    );
    const request = http.expectOne(`${eventUrl}/publish`);
    expect(request.request.body).toEqual({
      expectedEventVersion: 4,
      expectedTournamentVersions: { 'trn/opaque': 3 },
    });
    request.flush(managed);
    await expect(response).resolves.toEqual(managed);
  });

  it('addresses mutations by exact Event and Tournament IDs and sends the CAS fence', async () => {
    const { api, http } = setup();
    const headers = new Headers({
      Authorization: 'Bearer organiser',
      'Idempotency-Key': 'enroll-command',
    });
    const body = {
      expectedCompetitionVersion: 7,
      entryID: 'entry-1',
      participantID: 'entry-1',
      displayName: 'Ada',
      publicDisplayName: false,
    };
    const response = api.enrollTournament(managed, tournament, body, headers);
    const request = http.expectOne(`${tournamentUrl}/entries`);
    expect(request.request.method).toBe('POST');
    expect(request.request.body).toEqual(body);
    expect(request.request.headers.get('Idempotency-Key')).toBe('enroll-command');
    expect(request.request.url).not.toContain(tournament.competitionID);
    expect(request.request.url).not.toContain(segment(managed.spaceID));
    request.flush(tournament);
    await expect(response).resolves.toEqual(tournament);
  });

  it('uses the same exact scope for a contest scheduling transition', async () => {
    const { api, http } = setup();
    const headers = new Headers({ 'Idempotency-Key': 'schedule-command' });
    const body = {
      expectedCompetitionVersion: 7,
      windowStartsAt: '2026-08-15T18:00:00Z',
      windowEndsAt: '2026-08-15T20:00:00Z',
      deadlineAt: '2026-08-15T19:00:00Z',
    };
    const response = api.scheduleContest(managed, tournament, 'contest/1', body, headers);
    const request = http.expectOne(
      `${tournamentUrl}/contests/${segment('contest/1')}/schedule`,
    );
    expect(request.request.body).toEqual(body);
    expect(request.request.url).not.toContain(tournament.competitionID);
    request.flush(tournament);
    await expect(response).resolves.toEqual(tournament);
  });
});
