import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import {
  Injectable,
  InjectionToken,
  REQUEST_CONTEXT,
  TransferState,
  inject,
  makeStateKey,
} from '@angular/core';
import type { StateKey } from '@angular/core';
import { firstValueFrom } from 'rxjs';
import {
  AddTournamentRequest,
  ConfirmScheduleRequest,
  CreateEventRequest,
  EnrollTournamentRequest,
  EventManageProjection,
  EventOwnerSpace,
  EventProjection,
  LockTournamentRequest,
  PublishEventRequest,
  RecordResultRequest,
  ScheduleContestRequest,
  SportDescriptor,
  TournamentActivityDescriptor,
  TournamentDetailProjection,
  TournamentManageProjection,
} from './event.models';

export type EventApi = Readonly<{
  listEvents(): Promise<readonly EventProjection[]>;
  listOrganiserEvents(
    spaceID: string,
    headers: Headers,
  ): Promise<readonly EventManageProjection[]>;
  eventSpaces(headers: Headers): Promise<readonly EventOwnerSpace[]>;
  sports(): Promise<readonly SportDescriptor[]>;
  activities(): Promise<readonly TournamentActivityDescriptor[]>;
  getEvent(path: string): Promise<EventProjection>;
  getTournament(eventPath: string, tournamentSlug: string): Promise<TournamentDetailProjection>;
  getOrganiserEvent(path: string, headers: Headers): Promise<EventManageProjection>;
  refreshOrganiserEvent(
    event: EventManageProjection,
    headers: Headers,
  ): Promise<EventManageProjection>;
  createEvent(request: CreateEventRequest, headers: Headers): Promise<EventManageProjection>;
  addTournament(
    event: EventManageProjection,
    request: AddTournamentRequest,
    headers: Headers,
  ): Promise<EventManageProjection>;
  publishEvent(event: EventManageProjection, headers: Headers): Promise<EventManageProjection>;
  enrollTournament(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    request: EnrollTournamentRequest,
    headers: Headers,
  ): Promise<TournamentManageProjection>;
  lockTournament(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    request: LockTournamentRequest,
    headers: Headers,
  ): Promise<TournamentManageProjection>;
  scheduleContest(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: ScheduleContestRequest,
    headers: Headers,
  ): Promise<TournamentManageProjection>;
  confirmSchedule(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: ConfirmScheduleRequest,
    headers: Headers,
  ): Promise<TournamentManageProjection>;
  recordResult(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: RecordResultRequest,
    headers: Headers,
  ): Promise<TournamentManageProjection>;
}>;

export type PublicEventApi = Pick<
  EventApi,
  'listEvents' | 'sports' | 'activities' | 'getEvent' | 'getTournament'
>;

export type EventSsrRequestContext = Readonly<{ eventApi?: PublicEventApi }>;

export const EVENT_API = new InjectionToken<EventApi>('EVENT_API', {
  factory: () => inject(ContextEventApi),
});

export const EVENT_ENDPOINTS = {
  publicEvents: '/api/v1/public/events',
  organiserEvents: '/api/v1/organiser/events',
  organiserEventPaths: '/api/v1/organiser/event-paths',
  eventSpaces: '/api/v1/organiser/event-spaces',
  sports: '/api/v1/public/events/sport-descriptors',
  activities: '/api/v1/public/events/activity-descriptors',
} as const;

export class EventApiError extends Error {
  constructor(
    readonly state: 'denied' | 'conflict' | 'offline' | 'unavailable' | 'not-found',
    message: string,
  ) {
    super(message);
  }
}

@Injectable({ providedIn: 'root' })
export class HttpEventApi implements EventApi {
  private readonly http = inject(HttpClient);

  listEvents() {
    return this.request<readonly EventProjection[]>('get', EVENT_ENDPOINTS.publicEvents);
  }

  listOrganiserEvents(spaceID: string, headers: Headers) {
    return this.request<readonly EventManageProjection[]>(
      'get',
      `${EVENT_ENDPOINTS.organiserEvents}?spaceID=${encodeURIComponent(spaceID)}`,
      undefined,
      headers,
    );
  }

  eventSpaces(headers: Headers) {
    return this.request<readonly EventOwnerSpace[]>(
      'get',
      EVENT_ENDPOINTS.eventSpaces,
      undefined,
      headers,
    );
  }

  sports() {
    return this.request<readonly SportDescriptor[]>('get', EVENT_ENDPOINTS.sports);
  }

  activities() {
    return this.request<readonly TournamentActivityDescriptor[]>('get', EVENT_ENDPOINTS.activities);
  }

  getEvent(path: string) {
    return this.request<EventProjection>(
      'get',
      `${EVENT_ENDPOINTS.publicEvents}/${encodeEventPath(path)}`,
    );
  }

  getTournament(eventPath: string, tournamentSlug: string) {
    return this.request<TournamentDetailProjection>(
      'get',
      `${EVENT_ENDPOINTS.publicEvents}/${encodeEventPath(eventPath)}/tournaments/${encodeURIComponent(tournamentSlug)}`,
    );
  }

  getOrganiserEvent(path: string, headers: Headers) {
    return this.request<EventManageProjection>(
      'get',
      `${EVENT_ENDPOINTS.organiserEventPaths}/${base64Url(canonicalEventPath(path))}`,
      undefined,
      headers,
    );
  }

  refreshOrganiserEvent(event: EventManageProjection, headers: Headers) {
    return this.request<EventManageProjection>('get', eventEndpoint(event), undefined, headers);
  }

  createEvent(request: CreateEventRequest, headers: Headers) {
    return this.request<EventManageProjection>(
      'post',
      EVENT_ENDPOINTS.organiserEvents,
      request,
      headers,
    );
  }

  addTournament(
    event: EventManageProjection,
    request: AddTournamentRequest,
    headers: Headers,
  ) {
    return this.request<EventManageProjection>(
      'post',
      `${eventEndpoint(event)}/tournaments`,
      request,
      headers,
    );
  }

  publishEvent(event: EventManageProjection, headers: Headers) {
    const request: PublishEventRequest = {
      expectedEventVersion: event.version,
      expectedTournamentVersions: Object.fromEntries(
        event.tournaments.map((tournament) => [tournament.tournamentID, tournament.version]),
      ),
    };
    return this.request<EventManageProjection>(
      'post',
      `${eventEndpoint(event)}/publish`,
      request,
      headers,
    );
  }

  enrollTournament(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    request: EnrollTournamentRequest,
    headers: Headers,
  ) {
    return this.request<TournamentManageProjection>(
      'post',
      `${tournamentEndpoint(event, tournament)}/entries`,
      request,
      headers,
    );
  }

  lockTournament(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    request: LockTournamentRequest,
    headers: Headers,
  ) {
    return this.request<TournamentManageProjection>(
      'post',
      `${tournamentEndpoint(event, tournament)}/lock`,
      request,
      headers,
    );
  }

  scheduleContest(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: ScheduleContestRequest,
    headers: Headers,
  ) {
    return this.request<TournamentManageProjection>(
      'post',
      `${contestEndpoint(event, tournament, contestID)}/schedule`,
      request,
      headers,
    );
  }

  confirmSchedule(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: ConfirmScheduleRequest,
    headers: Headers,
  ) {
    return this.request<TournamentManageProjection>(
      'post',
      `${contestEndpoint(event, tournament, contestID)}/schedule-confirmation`,
      request,
      headers,
    );
  }

  recordResult(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: RecordResultRequest,
    headers: Headers,
  ) {
    return this.request<TournamentManageProjection>(
      'post',
      `${contestEndpoint(event, tournament, contestID)}/result`,
      request,
      headers,
    );
  }

  private async request<T>(
    method: 'get' | 'post',
    url: string,
    body?: unknown,
    protectedHeaders?: Headers,
  ): Promise<T> {
    const headers = protectedHeaders ? Object.fromEntries(protectedHeaders.entries()) : undefined;
    try {
      return await firstValueFrom(
        this.http.request(method, url, {
          body,
          headers,
          responseType: 'json',
        }) as import('rxjs').Observable<T>,
      );
    } catch (error) {
      throw this.error(error);
    }
  }

  private error(error: unknown): EventApiError {
    if (!(error instanceof HttpErrorResponse))
      return new EventApiError('offline', 'Check your connection and try again.');
    if (error.status === 401 || error.status === 403)
      return new EventApiError('denied', 'You do not have organiser access for this event.');
    if (error.status === 409 || error.status === 412)
      return new EventApiError(
        'conflict',
        'This tournament changed. Refresh and review the current version.',
      );
    if (error.status === 404) return new EventApiError('not-found', 'That event was not found.');
    return new EventApiError('unavailable', 'Event service is temporarily unavailable.');
  }
}

// An Event is named by its own opaque Event ID in exactly one base64url path
// segment, and a Tournament by its own. No Space or Competition identity ever
// appears in the route.
function eventEndpoint(event: EventManageProjection): string {
  return `${EVENT_ENDPOINTS.organiserEvents}/${base64Url(event.eventID)}`;
}

function tournamentEndpoint(
  event: EventManageProjection,
  tournament: TournamentManageProjection,
): string {
  return `${eventEndpoint(event)}/tournaments/${base64Url(tournament.tournamentID)}`;
}

function contestEndpoint(
  event: EventManageProjection,
  tournament: TournamentManageProjection,
  contestID: string,
): string {
  return `${tournamentEndpoint(event, tournament)}/contests/${base64Url(contestID)}`;
}

function canonicalEventPath(path: string): string {
  return `/events/${path.replace(/^\/+|\/+$/g, '')}`;
}

function base64Url(value: string): string {
  let binary = '';
  for (const byte of new TextEncoder().encode(value)) binary += String.fromCharCode(byte);
  return btoa(binary).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/u, '');
}

function encodeEventPath(path: string): string {
  return path
    .split('/')
    .filter((segment) => segment.length > 0)
    .map((segment) => encodeURIComponent(segment))
    .join('/');
}

function eventStateKey<T>(operation: string, ...segments: string[]) {
  return makeStateKey<T>(`competios.event.${operation}:${segments.join(':')}`);
}

@Injectable({ providedIn: 'root' })
export class ContextEventApi implements EventApi {
  private readonly http = inject(HttpEventApi);
  private readonly transferState = inject(TransferState);
  private readonly requestContext = inject(REQUEST_CONTEXT, {
    optional: true,
  }) as EventSsrRequestContext | null;

  listEvents() {
    return this.publicRead(
      eventStateKey<readonly EventProjection[]>('list'),
      (api) => api.listEvents(),
      () => this.http.listEvents(),
    );
  }

  sports() {
    return this.publicRead(
      eventStateKey<readonly SportDescriptor[]>('sports'),
      (api) => api.sports(),
      () => this.http.sports(),
    );
  }

  activities() {
    return this.publicRead(
      eventStateKey<readonly TournamentActivityDescriptor[]>('activities'),
      (api) => api.activities(),
      () => this.http.activities(),
    );
  }

  getEvent(path: string) {
    return this.publicRead(
      eventStateKey<EventProjection>('detail', path),
      (api) => api.getEvent(path),
      () => this.http.getEvent(path),
    );
  }

  getTournament(eventPath: string, tournamentSlug: string) {
    return this.publicRead(
      eventStateKey<TournamentDetailProjection>('tournament', eventPath, tournamentSlug),
      (api) => api.getTournament(eventPath, tournamentSlug),
      () => this.http.getTournament(eventPath, tournamentSlug),
    );
  }

  listOrganiserEvents(spaceID: string, headers: Headers) {
    return this.http.listOrganiserEvents(spaceID, headers);
  }

  eventSpaces(headers: Headers) {
    return this.http.eventSpaces(headers);
  }

  getOrganiserEvent(path: string, headers: Headers) {
    return this.http.getOrganiserEvent(path, headers);
  }

  refreshOrganiserEvent(event: EventManageProjection, headers: Headers) {
    return this.http.refreshOrganiserEvent(event, headers);
  }

  createEvent(request: CreateEventRequest, headers: Headers) {
    return this.http.createEvent(request, headers);
  }

  addTournament(
    event: EventManageProjection,
    request: AddTournamentRequest,
    headers: Headers,
  ) {
    return this.http.addTournament(event, request, headers);
  }

  publishEvent(event: EventManageProjection, headers: Headers) {
    return this.http.publishEvent(event, headers);
  }

  enrollTournament(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    request: EnrollTournamentRequest,
    headers: Headers,
  ) {
    return this.http.enrollTournament(event, tournament, request, headers);
  }

  lockTournament(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    request: LockTournamentRequest,
    headers: Headers,
  ) {
    return this.http.lockTournament(event, tournament, request, headers);
  }

  scheduleContest(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: ScheduleContestRequest,
    headers: Headers,
  ) {
    return this.http.scheduleContest(event, tournament, contestID, request, headers);
  }

  confirmSchedule(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: ConfirmScheduleRequest,
    headers: Headers,
  ) {
    return this.http.confirmSchedule(event, tournament, contestID, request, headers);
  }

  recordResult(
    event: EventManageProjection,
    tournament: TournamentManageProjection,
    contestID: string,
    request: RecordResultRequest,
    headers: Headers,
  ) {
    return this.http.recordResult(event, tournament, contestID, request, headers);
  }

  private async publicRead<T>(
    key: StateKey<T>,
    fromContext: (api: PublicEventApi) => Promise<T>,
    fromHttp: () => Promise<T>,
  ): Promise<T> {
    if (this.transferState.hasKey(key)) {
      const value = this.transferState.get(key, undefined as T);
      this.transferState.remove(key);
      return value;
    }
    const contextApi = this.requestContext?.eventApi;
    const value = contextApi ? await fromContext(contextApi) : await fromHttp();
    if (contextApi) this.transferState.set(key, value);
    return value;
  }
}
