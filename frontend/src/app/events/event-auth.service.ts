import { Injectable, InjectionToken, PLATFORM_ID, inject } from '@angular/core';
import { isPlatformBrowser } from '@angular/common';

export type EventAuthBoundary = Readonly<{ requireSignIn(): Promise<Headers> }>;
export const EVENT_AUTH = new InjectionToken<EventAuthBoundary>('EVENT_AUTH', { factory: () => inject(LazyEventAuthBoundary) });
declare global { interface Window { competiosAuthBoundary?: { requireHeaders(): Promise<Record<string, string>> } } }
@Injectable({ providedIn: 'root' })
export class LazyEventAuthBoundary implements EventAuthBoundary {
  private readonly platformID = inject(PLATFORM_ID);
  async requireSignIn(): Promise<Headers> {
    if (!isPlatformBrowser(this.platformID) || !window.competiosAuthBoundary) throw new Error('Sign-in is unavailable right now. Your draft is still saved.');
    return new Headers(await window.competiosAuthBoundary.requireHeaders());
  }
}
