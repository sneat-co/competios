import { Injectable, InjectionToken, PLATFORM_ID, inject } from '@angular/core';
import { isPlatformBrowser } from '@angular/common';

export type EventAuthSession = Readonly<{ headers: Headers; subject: string }>;

export type EventAuthBoundary = Readonly<{
  requireSignIn(): Promise<Headers>;
  /** Firebase uid / API principal subject after sign-in (needed for participantId). */
  requireSession(): Promise<EventAuthSession>;
}>;

export const EVENT_AUTH = new InjectionToken<EventAuthBoundary>('EVENT_AUTH', {
  factory: () => inject(LazyEventAuthBoundary),
});

declare global {
  interface Window {
    competiosAuthBoundary?: {
      requireHeaders(): Promise<Record<string, string>>;
      requireSubject?(): Promise<string>;
    };
  }
}

@Injectable({ providedIn: 'root' })
export class LazyEventAuthBoundary implements EventAuthBoundary {
  private readonly platformID = inject(PLATFORM_ID);

  async requireSignIn(): Promise<Headers> {
    return (await this.requireSession()).headers;
  }

  async requireSession(): Promise<EventAuthSession> {
    if (!isPlatformBrowser(this.platformID) || !window.competiosAuthBoundary) {
      throw new Error('Sign-in is unavailable right now. Your draft is still saved.');
    }
    const boundary = window.competiosAuthBoundary;
    const headers = new Headers(await boundary.requireHeaders());
    const subject =
      (await boundary.requireSubject?.()) ?? subjectFromAuthorization(headers.get('authorization'));
    if (!subject) {
      throw new Error('Sign-in succeeded but no participant identity was available.');
    }
    return { headers, subject };
  }
}

/** Decode the Firebase ID token payload's `user_id` / `sub` without verifying it. */
function subjectFromAuthorization(authorization: string | null): string {
  if (!authorization?.toLowerCase().startsWith('bearer ')) return '';
  const token = authorization.slice('bearer '.length).trim();
  const payload = token.split('.')[1];
  if (!payload) return '';
  try {
    const json = JSON.parse(
      atob(payload.replaceAll('-', '+').replaceAll('_', '/')),
    ) as { user_id?: string; sub?: string };
    return json.user_id || json.sub || '';
  } catch {
    return '';
  }
}
