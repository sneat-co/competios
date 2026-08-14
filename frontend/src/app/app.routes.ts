import { Routes } from '@angular/router';
import { FormatDetailComponent } from './formats/format-detail.component';
import { FormatGalleryComponent } from './formats/format-gallery.component';

export const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'tournament-formats' },
  { path: 'tournament-formats', component: FormatGalleryComponent, title: 'Tournament formats | Competios.com' },
  { path: 'tournament-formats/:formatSlug', component: FormatDetailComponent, title: 'Tournament format guide | Competios.com' },
  { path: '**', redirectTo: 'tournament-formats' },
];
