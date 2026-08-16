import { expect, test } from '@playwright/test';
import {
  closedEvent,
  installMockAuth,
  mockRegistrationApis,
  openEvent,
} from './fixtures/registration';

test.describe('public event registration', () => {
  test('shows empty state when no tournament is enrolling', async ({ page }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', (error) => pageErrors.push(String(error)));

    await mockRegistrationApis(page, { event: closedEvent });
    await page.goto('/events/summer-open/register');

    await expect(page.getByRole('heading', { name: 'Register' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Registration is not open' })).toBeVisible();
    await expect(page.getByText('No tournament on this event is accepting entries')).toBeVisible();
    expect(pageErrors, `uncaught page errors:\n${pageErrors.join('\n')}`).toEqual([]);
  });

  test('selects a tournament, fills the entry, and shows a receipt after submit', async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', (error) => pageErrors.push(String(error)));

    let submitted: unknown;
    await installMockAuth(page);
    await mockRegistrationApis(page, {
      event: openEvent,
      onSubmit: (body) => {
        submitted = body;
      },
    });

    await page.goto('/events/summer-open/register');
    await expect(page.getByRole('heading', { name: 'Register' })).toBeVisible();
    await expect(page.getByText('Social draw')).toBeVisible();

    await page.getByRole('checkbox', { name: /Social draw/ }).check();
    await expect(page.getByLabel('Display name')).toBeVisible();
    await page.getByLabel('Display name').fill('Alex Raider');

    await page.getByRole('button', { name: 'Sign in and register' }).click();

    await expect(page.getByRole('heading', { name: 'Registration received' })).toBeVisible();
    await expect(page.getByText('reg-e2e-1')).toBeVisible();
    await expect(page.getByText('enrolled')).toBeVisible();

    expect(submitted).toMatchObject({
      eventId: 'evt-summer',
      expectedEventVersion: 3,
      selections: [
        {
          tournamentId: 'trn-social',
          participantId: 'acc-participant',
          displayName: 'Alex Raider',
        },
      ],
    });
    expect(pageErrors, `uncaught page errors:\n${pageErrors.join('\n')}`).toEqual([]);
  });

  test('restores a local draft selection after reload', async ({ page }) => {
    await installMockAuth(page);
    await mockRegistrationApis(page, { event: openEvent });

    await page.addInitScript(() => {
      localStorage.setItem(
        'competios:event-registration-draft:summer-open',
        JSON.stringify({
          commandID: 'reg-restored',
          selectedSlugs: ['social'],
          rows: [
            {
              slug: 'social',
              displayName: 'Draft Name',
              publicDisplayName: false,
              rosterUserIds: '',
            },
          ],
        }),
      );
    });

    await page.goto('/events/summer-open/register');
    await expect(page.getByRole('checkbox', { name: /Social draw/ })).toBeChecked();
    await expect(page.getByLabel('Display name')).toHaveValue('Draft Name');
  });
});
