import type { Page, Route } from '@playwright/test';

/** Mirrors the Vitest fixture in event-registration.component.spec.ts. */
export const openEvent = {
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
} as const;

export const closedEvent = {
  ...openEvent,
  tournaments: [
    {
      ...openEvent.tournaments[0],
      status: 'locked',
    },
  ],
} as const;

export const registrationDraft = {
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
} as const;

export const registrationReceipt = {
  registrationId: 'reg-e2e-1',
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
} as const;

export type RegistrationMocks = Readonly<{
  event?: typeof openEvent | typeof closedEvent;
  draft?: typeof registrationDraft;
  receipt?: typeof registrationReceipt;
  onSubmit?: (body: unknown, headers: Record<string, string>) => void;
}>;

/** Inject the Worker auth boundary the Angular app reads on submit. */
export async function installMockAuth(page: Page, subject = 'acc-participant') {
  await page.addInitScript((participantId) => {
    window.competiosAuthBoundary = {
      requireHeaders: async () => ({ Authorization: 'Bearer e2e-token' }),
      requireSubject: async () => participantId,
    };
  }, subject);
}

/** Stub public event + draft + participant registration HTTP. */
export async function mockRegistrationApis(page: Page, mocks: RegistrationMocks = {}) {
  const event = mocks.event ?? openEvent;
  const draft = mocks.draft ?? registrationDraft;
  const receipt = mocks.receipt ?? registrationReceipt;

  await page.route('**/api/v1/public/events/**', async (route: Route) => {
    const url = new URL(route.request().url());
    if (url.pathname.includes('/registration-draft/')) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(draft),
      });
      return;
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(event),
    });
  });

  await page.route('**/api/v1/participant/registrations', async (route: Route) => {
    if (route.request().method() !== 'POST') {
      await route.fulfill({ status: 404, body: 'not found' });
      return;
    }
    const headers = route.request().headers();
    let body: unknown = null;
    try {
      body = route.request().postDataJSON();
    } catch {
      body = route.request().postData();
    }
    mocks.onSubmit?.(body, headers);
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(receipt),
    });
  });
}
