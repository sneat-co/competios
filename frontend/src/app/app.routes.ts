import { Routes } from '@angular/router';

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
    title: 'Create event | Competios.com',
  },
  {
    path: 'events/:eventSlug',
    loadComponent: () =>
      import('./events/event-detail.component').then((module) => module.EventDetailComponent),
    title: 'Event | Competios.com',
  },
  { path: '**', redirectTo: 'tournament-formats' },
];
