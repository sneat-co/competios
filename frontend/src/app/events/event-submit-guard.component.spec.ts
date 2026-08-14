import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { describe, expect, it } from 'vitest';
import { EVENT_API, EventApi } from './event-api.service';
import { EVENT_AUTH } from './event-auth.service';
import { EventFormComponent } from './event-form.component';
describe('event submit accessibility and idempotence', () => {
  it('focuses name on invalid submit and does not duplicate an in-flight create', async () => {
    let calls = 0;
    let release!: () => void;
    const wait = new Promise<void>((resolve) => (release = resolve));
    const api: EventApi = {
      listEvents: async () => [],
      sports: async () => [{ key: 'chess', label: 'Chess' }],
      getEvent: async () => {
        throw Error('unused');
      },
      createEvent: async (request) => {
        calls++;
        await wait;
        return {
          id: 'event',
          slug: request.slug,
          name: request.name,
          description: request.description,
          kind: request.kind,
          status: 'draft',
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
    await fixture.componentInstance.submit();
    expect((document.activeElement as HTMLElement).id).toBe('event-name');
    fixture.componentInstance.form.patchValue({
      name: 'Chess',
      slug: 'chess',
      description: 'Friendly',
      kind: 'sport',
      sportKey: 'chess',
      primaryTournament: { name: 'Main', slug: 'main', amountMajor: 0 },
    });
    fixture.componentInstance.amountText.set('0.00');
    const one = fixture.componentInstance.submit();
    const two = fixture.componentInstance.submit();
    await Promise.resolve();
    expect(calls).toBe(1);
    release();
    await Promise.all([one, two]);
    fixture.nativeElement.remove();
  });
});
