import { Routes } from '@angular/router';
import { eventCreateDescriptorsResolver } from './events/event-create.resolver';

export const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'tournament-formats' },
  {
    path: 'tournament-formats',
    loadComponent: () =>
      import('./formats/format-gallery.component').then((module) => module.FormatGalleryComponent),
    title: 'Tournament formats | Competios.com',
  },
  {
    path: 'tournament-formats/:formatSlug',
    loadComponent: () =>
      import('./formats/format-detail.component').then((module) => module.FormatDetailComponent),
    title: 'Tournament format guide | Competios.com',
  },
  {
    path: 'events',
    loadComponent: () =>
      import('./events/event-list.component').then((module) => module.EventListComponent),
    title: 'Events | Competios.com',
  },
  {
    path: 'events/new',
    loadComponent: () =>
      import('./events/event-form.component').then((module) => module.EventFormComponent),
    resolve: { descriptors: eventCreateDescriptorsResolver },
    title: 'Create competition | Competios.com',
  },
  {
    path: 'events/:eventSlug/register',
    loadComponent: () =>
      import('./events/event-registration.component').then(
        (module) => module.EventRegistrationComponent,
      ),
    title: 'Register | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/register',
    loadComponent: () =>
      import('./events/event-registration.component').then(
        (module) => module.EventRegistrationComponent,
      ),
    title: 'Register | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/register',
    loadComponent: () =>
      import('./events/event-registration.component').then(
        (module) => module.EventRegistrationComponent,
      ),
    title: 'Register | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/register',
    loadComponent: () =>
      import('./events/event-registration.component').then(
        (module) => module.EventRegistrationComponent,
      ),
    title: 'Register | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5/register',
    loadComponent: () =>
      import('./events/event-registration.component').then(
        (module) => module.EventRegistrationComponent,
      ),
    title: 'Register | Competios.com',
  },
  {
    path: 'events/:eventSlug/manage',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    data: { manage: true },
    title: 'Manage event | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/manage',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    data: { manage: true },
    title: 'Manage event | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/manage',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    data: { manage: true },
    title: 'Manage event | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/manage',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    data: { manage: true },
    title: 'Manage event | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5/manage',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    data: { manage: true },
    title: 'Manage event | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5/tournaments/:tournamentSlug',
    loadComponent: () =>
      import('./events/event-tournament.component').then(
        (module) => module.EventTournamentComponent,
      ),
    title: 'Tournament | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/tournaments/:tournamentSlug',
    loadComponent: () =>
      import('./events/event-tournament.component').then(
        (module) => module.EventTournamentComponent,
      ),
    title: 'Tournament | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/tournaments/:tournamentSlug',
    loadComponent: () =>
      import('./events/event-tournament.component').then(
        (module) => module.EventTournamentComponent,
      ),
    title: 'Tournament | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/tournaments/:tournamentSlug',
    loadComponent: () =>
      import('./events/event-tournament.component').then(
        (module) => module.EventTournamentComponent,
      ),
    title: 'Tournament | Competios.com',
  },
  {
    path: 'events/:eventSegment1/tournaments/:tournamentSlug',
    loadComponent: () =>
      import('./events/event-tournament.component').then(
        (module) => module.EventTournamentComponent,
      ),
    title: 'Tournament | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    title: 'Event | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    title: 'Event | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    title: 'Event | Competios.com',
  },
  {
    path: 'events/:eventSegment1/:eventSegment2',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    title: 'Event | Competios.com',
  },
  {
    path: 'events/:eventSegment1',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    title: 'Event | Competios.com',
  },
  { path: '**', redirectTo: 'tournament-formats' },
];
