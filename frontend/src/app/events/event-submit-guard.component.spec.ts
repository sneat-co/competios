import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { sportCatalog } from '@sneat/extension-sportius-contract';
import { describe, expect, it, vi } from 'vitest';
import { EVENT_API, EventApi } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { EventFormComponent } from './event-form.component';

describe('event submit accessibility and idempotence', () => {
  it('focuses name on invalid submit, surfaces form errors, and does not duplicate an in-flight create', async () => {
    let calls = 0;
    let release!: () => void;
    const wait = new Promise<void>((resolve) => (release = resolve));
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
      sports: async () =>
        sportCatalog.map((sport) => ({
          key: sport.id,
          labelKey: sport.labelKey,
          ...(sport.id === 'other' ? { allowsOther: true } : {}),
        })),
      activities: async () => [
        {
          key: 'organiser-scored',
          label: 'Organiser-scored activity',
          description: 'The organiser records results.',
          supportedEntryKinds: ['individual', 'pair', 'team-space'],
          supportedFormats: ['single-elimination', 'round-robin'],
        },
      ],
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
      getEvent: async () => {
        throw Error('unused');
      },
      getTournament: async () => {
        throw Error('unused');
      },
      getOrganiserEvent: async () => {
        throw Error('unused');
      },
      refreshOrganiserEvent: async () => {
        throw Error('unused');
      },
      createEvent: async (request) => {
        calls++;
        await wait;
        return {
          slug: request.slug,
          canonicalPath: `/events/${request.slug}`,
          name: request.name,
          description: request.description,
          kind: request.kind,
          status: 'draft',
          version: 1,
          spaceID: 'owner-space',
          eventID: 'event-1',
          tournaments: [],
        };
      },
      addTournament: async () => {
        throw Error('unused');
      },
      publishEvent: async () => {
        throw Error('unused');
      },
    };
    await TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        { provide: EVENT_API, useValue: api },
        { provide: EVENT_AUTH, useValue: { requireSignIn: async () => new Headers() } },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(EventFormComponent);
    document.body.append(fixture.nativeElement);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    await vi.waitFor(() => {
      expect(fixture.componentInstance.sports().length).toBeGreaterThan(0);
      expect(fixture.componentInstance.activities().length).toBe(1);
    });
    await fixture.componentInstance.submit();
    expect((document.activeElement as HTMLElement).id).toBe('event-name');
    expect(fixture.componentInstance.actionError()).toContain('Correct the highlighted fields');
    expect(fixture.componentInstance.showError(fixture.componentInstance.form.controls.name)).toBe(
      true,
    );
    fixture.componentInstance.form.patchValue({
      name: 'Chess',
      slug: 'chess',
      description: 'Friendly',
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
    fixture.detectChanges();
    expect(fixture.componentInstance.form.valid).toBe(true);
    const one = fixture.componentInstance.submit();
    const two = fixture.componentInstance.submit();
    await vi.waitFor(() => expect(calls).toBe(1));
    release();
    await Promise.all([one, two]);
    fixture.nativeElement.remove();
  });
});
