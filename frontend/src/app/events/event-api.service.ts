import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Injectable, InjectionToken, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';
import { CreateEventRequest, CreateTournamentRequest, EventProjection, SportDescriptor } from './event.models';

export type EventApi = Readonly<{ listEvents(): Promise<readonly EventProjection[]>; sports(): Promise<readonly SportDescriptor[]>; getEvent(slug: string): Promise<EventProjection>; createEvent(request: CreateEventRequest, headers: Headers): Promise<EventProjection>; addTournament(slug: string, request: CreateTournamentRequest, headers: Headers): Promise<EventProjection>; publishEvent(slug: string, headers: Headers): Promise<EventProjection> }>;
export const EVENT_API = new InjectionToken<EventApi>('EVENT_API', { factory: () => inject(HttpEventApi) });
/** Keep this map as the only pre-Task-2 API coupling. */
export const EVENT_ENDPOINTS = { events: '/api/v1/events', sports: '/api/v1/events/sport-descriptors' } as const;
export class EventApiError extends Error { constructor(readonly state: 'denied' | 'conflict' | 'offline' | 'unavailable' | 'not-found', message: string) { super(message); } }

@Injectable({ providedIn: 'root' })
export class HttpEventApi implements EventApi {
  private readonly http = inject(HttpClient);
  async listEvents() { return this.request<readonly EventProjection[]>('get', EVENT_ENDPOINTS.events); }
  async sports() { return this.request<readonly SportDescriptor[]>('get', EVENT_ENDPOINTS.sports); }
  async getEvent(slug: string) { return this.request<EventProjection>('get', `${EVENT_ENDPOINTS.events}/${encodeURIComponent(slug)}`); }
  async createEvent(request: CreateEventRequest, headers: Headers) { return this.request<EventProjection>('post', EVENT_ENDPOINTS.events, request, headers); }
  async addTournament(slug: string, request: CreateTournamentRequest, headers: Headers) { return this.request<EventProjection>('post', `${EVENT_ENDPOINTS.events}/${encodeURIComponent(slug)}/tournaments`, request, headers); }
  async publishEvent(slug: string, headers: Headers) { return this.request<EventProjection>('post', `${EVENT_ENDPOINTS.events}/${encodeURIComponent(slug)}/publish`, {}, headers); }
  private async request<T>(method: 'get' | 'post', url: string, body?: unknown, protectedHeaders?: Headers): Promise<T> {
    const headers = protectedHeaders ? Object.fromEntries(protectedHeaders.entries()) : undefined;
    try { return await firstValueFrom(this.http.request(method, url, { body, headers, responseType: 'json' }) as import('rxjs').Observable<T>); }
    catch (error) { throw this.error(error); }
  }
  private error(error: unknown): EventApiError {
    if (!(error instanceof HttpErrorResponse)) return new EventApiError('offline', 'Check your connection and try again.');
    if (error.status === 401 || error.status === 403) return new EventApiError('denied', 'You do not have organiser access for this event.');
    if (error.status === 409 || error.status === 412) return new EventApiError('conflict', 'This event changed. Refresh and review the current version.');
    if (error.status === 404) return new EventApiError('not-found', 'That event was not found.');
    return new EventApiError('unavailable', 'Event service is temporarily unavailable.');
  }
}
