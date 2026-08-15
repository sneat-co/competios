import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { describe, expect, it } from 'vitest';
import { EVENT_API, EventApi } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { EventDetailComponent } from './event-detail.component';
import { EventProjection, ParticipationPrice } from './event.models';

const free: ParticipationPrice = {
  offerID: 'offer-free',
  offerVersion: 1,
  amountMinor: 0,
  currency: 'EUR',
  chargeBasis: 'per_entry',
  offerChecksum: 'sha256:free',
  fulfilmentMode: 'direct',
};

const paid: ParticipationPrice = {
  offerID: 'offer-paid',
  offerVersion: 2,
  amountMinor: 2500,
  currency: 'EUR',
  chargeBasis: 'per_entry',
  offerChecksum: 'sha256:paid',
  fulfilmentMode: 'book-online',
};

function tournament(slug: string, name: string, price: ParticipationPrice) {
  return {
    slug,
    canonicalPath: `/events/summer-open/tournaments/${slug}`,
    name,
    activityKey: 'organiser-scored',
    entryKind: 'individual' as const,
    format: 'single-elimination',
    capacity: 8,
    admission: 'open',
    lifecycle: 'published',
    status: 'enrolling',
    version: 2,
    competitionVersion: 3,
    enrolledCount: 0,
    waitlistedCount: 0,
    price,
  };
}

const event: EventProjection = {
  slug: 'summer-open',
  canonicalPath: '/events/summer-open',
  name: 'Summer Open',
  description: 'One Event, two very different entry offers.',
  kind: 'other',
  tags: ['community'],
  status: 'published',
  version: 3,
  tournaments: [
    tournament('social', 'Social draw', free),
    tournament('championship', 'Championship draw', paid),
  ],
};

describe('public Event detail with mixed Tournament offers', () => {
  it('prices each Tournament from its own offer and names how each is fulfilled', async () => {
    const api = {
      getEvent: async () => event,
      activities: async () => [],
    } as unknown as EventApi;
    await TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: EVENT_API, useValue: api },
        {
          provide: EVENT_AUTH,
          useValue: {
            requireSignIn: async () => {
              throw Error('the public Event page never signs anybody in');
            },
          },
        },
        {
          provide: ActivatedRoute,
          useValue: { snapshot: { paramMap: convertToParamMap({ eventSlug: 'summer-open' }) } },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(EventDetailComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    const text: string = fixture.nativeElement.textContent;
    expect(text).toContain('Social draw');
    expect(text).toContain('Championship draw');
    // An Event has no aggregate price: the free draw stays free next to a paid
    // one, and each carries the fulfilment mode its own amount forces.
    expect(text).toContain('€0.00');
    expect(text).toContain('€25.00');
    expect(text).toContain('the organiser handles entry outside Competios');
    expect(text).toContain('Competios books the place');
    // A public visitor sees no organiser desk.
    expect(text).not.toContain('Organiser desk');
    expect(text).not.toContain('Publish event and tournaments');
  });
});
