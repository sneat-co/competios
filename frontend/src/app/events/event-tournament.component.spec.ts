import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { describe, expect, it } from 'vitest';
import { EVENT_API, EventApi } from './event-api.service';
import { EventTournamentComponent } from './event-tournament.component';

describe('public nested Tournament detail', () => {
  it('loads the exact event-scoped slug and renders the registration capacity and offer', async () => {
    let requested: readonly string[] = [];
    const api = {
      getTournament: async (eventSlug: string, tournamentSlug: string) => {
        requested = [eventSlug, tournamentSlug];
        return {
          eventCanonicalPath: `/events/${eventSlug}`,
          tournament: {
            slug: tournamentSlug,
            canonicalPath: `/events/${eventSlug}/tournaments/${tournamentSlug}`,
            name: 'Pairs Cup',
            description: 'Community games',
            activityKey: 'organiser-scored',
            entryKind: 'pair' as const,
            format: 'single-elimination',
            capacity: 6,
            admission: 'open',
            price: {
              offerID: 'offer-1',
              offerVersion: 1,
              amountMinor: 2500,
              currency: 'EUR',
              chargeBasis: 'per_entry',
              offerChecksum: 'sha256:abc',
              fulfilmentMode: 'book-online' as const,
            },
            lifecycle: 'published',
            status: 'enrolling',
            version: 2,
            competitionVersion: 8,
            enrolledCount: 6,
            waitlistedCount: 0,
          },
          matches: [
            {
              round: 2,
              roundName: 'Final',
              position: 1,
              status: 'completed',
              schedulingStatus: 'confirmed',
              scheduledAt: '2026-08-15T19:30:00Z',
              participants: [
                {
                  displayName: 'Ada',
                  rank: 1,
                  result: 'finished',
                  advanced: true,
                },
                {
                  displayName: 'Contestant 2',
                  rank: 2,
                  result: 'finished',
                  advanced: false,
                },
              ],
            },
          ],
          standings: [
            {
              rank: 1,
              displayName: 'Ada',
              played: 3,
              wins: 3,
              draws: 0,
              losses: 0,
              points: 9,
            },
            {
              rank: 2,
              displayName: 'Contestant 2',
              played: 3,
              wins: 2,
              draws: 0,
              losses: 1,
              points: 6,
            },
          ],
          champion: 'Ada',
        };
      },
    } as unknown as EventApi;
    await TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: EVENT_API, useValue: api },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: {
              paramMap: convertToParamMap({
                eventSegment1: 'world-cup',
                eventSegment2: '2026',
                eventSegment3: 'winter',
                eventSegment4: 'amateur',
                eventSegment5: 'dublin',
                tournamentSlug: 'pairs',
              }),
            },
          },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(EventTournamentComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(requested).toEqual(['world-cup/2026/winter/amateur/dublin', 'pairs']);
    expect(fixture.nativeElement.textContent).toContain('Pairs Cup');
    expect(fixture.nativeElement.textContent).toContain('6 places');
    expect(fixture.nativeElement.textContent).toContain('€25.00');
    expect(fixture.nativeElement.textContent).toContain('Competios books the place');
    expect(fixture.nativeElement.textContent).toContain('Final · Match 1');
    expect(fixture.nativeElement.textContent).toContain('Ada');
    expect(fixture.nativeElement.textContent).toContain('Contestant 2');
    expect(fixture.nativeElement.textContent).toContain('Advances');
    expect(fixture.nativeElement.textContent).toContain('Eliminated');
    expect(fixture.nativeElement.textContent).toContain('Standings');
    expect(fixture.nativeElement.textContent).toContain('Champion');
    expect(fixture.nativeElement.querySelector('time')?.getAttribute('datetime')).toBe(
      '2026-08-15T19:30:00Z',
    );
    expect(
      fixture.nativeElement.querySelector('[role="region"][aria-label="Tournament standings"]'),
    ).not.toBeNull();
    expect(fixture.nativeElement.querySelectorAll('.tournament-match')).toHaveLength(1);
  });
});
