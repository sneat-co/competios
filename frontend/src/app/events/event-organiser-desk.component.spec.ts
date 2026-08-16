import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { describe, expect, it } from 'vitest';
import { EVENT_API, EventApi } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { EventDetailComponent } from './event-detail.component';
import { DeskContest, EventManageProjection, TournamentManageProjection } from './event.models';

const initialTournament: TournamentManageProjection = {
  slug: 'main',
  canonicalPath: '/events/summer-open/tournaments/main',
  name: 'Main',
  activityKey: 'organiser-scored',
  entryKind: 'individual',
  format: 'single-elimination',
  capacity: 2,
  admission: 'open',
  lifecycle: 'draft',
  status: 'enrolling',
  version: 1,
  competitionVersion: 7,
  enrolledCount: 1,
  waitlistedCount: 0,
  price: {
    offerID: 'offer-1',
    offerVersion: 1,
    amountMinor: 0,
    currency: 'EUR',
    chargeBasis: 'per_entry',
    offerChecksum: 'sha256:free',
    fulfilmentMode: 'direct',
  },
  tournamentID: 'tournament-1',
  competitionID: 'competition-1',
  entries: [{ entryID: 'entry-bob', displayName: 'Bob', publicDisplayName: true }],
  waitlist: [],
  contests: [],
};

const initialEvent: EventManageProjection = {
  slug: 'summer-open',
  canonicalPath: '/events/summer-open',
  name: 'Summer Open',
  kind: 'other',
  status: 'published',
  version: 2,
  spaceID: 'space-1',
  eventID: 'event-1',
  primaryTournamentId: 'tournament-1',
  tournaments: [initialTournament],
};

function withTournament(
  event: EventManageProjection,
  tournament: TournamentManageProjection,
): EventManageProjection {
  return { ...event, tournaments: [tournament] };
}

describe('authenticated organiser tournament desk', () => {
  it('carries each returned Competition version through enrollment, bracket, schedule and result', async () => {
    const versions: number[] = [];
    const headersSeen: string[] = [];
    let current = initialTournament;
    let addedEntryID = '';
    let readyContest: DeskContest = {
      contestID: 'contest-1',
      revision: 1,
      round: 1,
      position: 1,
      status: 'ready',
      schedulingStatus: 'not-requested',
      entryIDs: ['entry-bob'],
    };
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
      eventSpaces: async () => [],
      sports: async () => [],
      activities: async () => [
        {
          key: 'organiser-scored',
          label: 'Organiser-scored activity',
          description: 'The organiser records results.',
          supportedEntryKinds: ['individual', 'pair', 'team-space'],
          supportedFormats: ['single-elimination', 'round-robin'],
        },
      ],
      getEvent: async () => initialEvent,
      getTournament: async () => {
        throw Error('unused');
      },
      getOrganiserEvent: async () => withTournament(initialEvent, current),
      refreshOrganiserEvent: async () => withTournament(initialEvent, current),
      createEvent: async () => initialEvent,
      addTournament: async () => initialEvent,
      publishEvent: async () => initialEvent,
      enrollTournament: async (event, tournament, request, headers) => {
        expect(event.eventID).toBe('event-1');
        expect(tournament.tournamentID).toBe('tournament-1');
        versions.push(request.expectedCompetitionVersion);
        expect(request.publicDisplayName).toBe(false);
        headersSeen.push(headers.get('Idempotency-Key') ?? '');
        addedEntryID = request.entryID;
        current = {
          ...tournament,
          competitionVersion: 8,
          enrolledCount: 2,
          entries: [
            ...tournament.entries,
            {
              entryID: request.entryID,
              displayName: request.displayName,
              publicDisplayName: request.publicDisplayName,
            },
          ],
        };
        return current;
      },
      lockTournament: async (_event, tournament, request, headers) => {
        versions.push(request.expectedCompetitionVersion);
        headersSeen.push(headers.get('Idempotency-Key') ?? '');
        expect(request.adminOrder).toEqual(['entry-bob', addedEntryID]);
        readyContest = { ...readyContest, entryIDs: ['entry-bob', addedEntryID] };
        current = {
          ...tournament,
          status: 'locked',
          competitionVersion: 9,
          contests: [readyContest],
        };
        return current;
      },
      scheduleContest: async (_event, tournament, contestID, request, headers) => {
        versions.push(request.expectedCompetitionVersion);
        headersSeen.push(headers.get('Idempotency-Key') ?? '');
        expect(contestID).toBe('contest-1');
        current = {
          ...tournament,
          competitionVersion: 10,
          contests: [{ ...readyContest, schedulingStatus: 'negotiating' }],
        };
        return current;
      },
      confirmSchedule: async (_event, tournament, contestID, request, headers) => {
        versions.push(request.expectedCompetitionVersion);
        headersSeen.push(headers.get('Idempotency-Key') ?? '');
        expect(contestID).toBe('contest-1');
        current = {
          ...tournament,
          competitionVersion: 11,
          contests: [{ ...readyContest, schedulingStatus: 'confirmed' }],
        };
        return current;
      },
      recordResult: async (_event, tournament, contestID, request, headers) => {
        versions.push(request.expectedCompetitionVersion);
        headersSeen.push(headers.get('Idempotency-Key') ?? '');
        expect(contestID).toBe('contest-1');
        expect(request.placements.map((placement) => placement.entryID)).toEqual([
          'entry-bob',
          addedEntryID,
        ]);
        current = {
          ...tournament,
          status: 'completed',
          competitionVersion: 12,
          champion: 'Bob',
          contests: [
            {
              ...readyContest,
              status: 'completed',
              schedulingStatus: 'confirmed',
            },
          ],
        };
        return current;
      },
    };

    await TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: EVENT_API, useValue: api },
        { provide: EVENT_AUTH, useValue: { requireSignIn: async () => new Headers() } },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: {
              paramMap: convertToParamMap({ eventSlug: 'summer-open' }),
              data: { manage: true },
            },
          },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(EventDetailComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    await fixture.componentInstance.load();

    const deskTournament = () => fixture.componentInstance.organiserEvent()!.tournaments[0];
    fixture.componentInstance.enrollForm.setValue({
      displayName: 'Ada',
      publicDisplayName: false,
    });
    await fixture.componentInstance.enroll(deskTournament());
    await fixture.componentInstance.lock(deskTournament());
    await fixture.componentInstance.schedule(deskTournament(), 'contest-1');
    await fixture.componentInstance.confirm(deskTournament(), 'contest-1');
    await fixture.componentInstance.recordFirstWinner(
      deskTournament(),
      'contest-1',
      readyContest.entryIDs!,
    );

    expect(versions).toEqual([7, 8, 9, 10, 11]);
    expect(headersSeen.every(Boolean)).toBe(true);
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain('Anonymous on public pages');
    expect(fixture.componentInstance.organiserEvent()?.tournaments[0]).toMatchObject({
      competitionVersion: 12,
      status: 'completed',
      champion: 'Bob',
    });
    expect(fixture.nativeElement.textContent).toContain('Champion: Bob');
    expect(fixture.nativeElement.textContent).toContain(
      'the organiser handles entry outside Competios',
    );
    expect(fixture.nativeElement.textContent).toContain('/events/summer-open');
    expect(fixture.nativeElement.textContent).toContain('Add another tournament');
    expect(fixture.nativeElement.textContent).toContain('Publish event and tournaments');
    expect(
      fixture.nativeElement.querySelector('a[href="/events/summer-open/tournaments/main"]'),
    ).toBeNull();
  });
});
