import { RenderMode, ServerRoute } from '@angular/ssr';

export const serverRoutes: ServerRoute[] = [
  {
    path: 'events/:eventSlug/manage',
    renderMode: RenderMode.Client,
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/manage',
    renderMode: RenderMode.Client,
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/manage',
    renderMode: RenderMode.Client,
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/manage',
    renderMode: RenderMode.Client,
  },
  {
    path: 'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5/manage',
    renderMode: RenderMode.Client,
  },
  {
    path: '**',
    renderMode: RenderMode.Server,
  },
];
