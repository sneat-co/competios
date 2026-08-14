import { ApplicationConfig, provideBrowserGlobalErrorListeners } from '@angular/core';
import { provideRouter } from '@angular/router';

import { routes } from './app.routes';
import { provideClientHydration } from '@angular/platform-browser';
import { providePrimeNG } from 'primeng/config';
import { BaseStyle } from 'primeng/base';
import { PrimeNgExternalBaseStyle } from './primeng-external-base-style';
import { provideHttpClient, withFetch } from '@angular/common/http';

export const appConfig: ApplicationConfig = {
  providers: [
    provideBrowserGlobalErrorListeners(),
    provideRouter(routes),
    provideClientHydration(),
    provideHttpClient(withFetch()),
    providePrimeNG({ unstyled: true }),
    { provide: BaseStyle, useClass: PrimeNgExternalBaseStyle },
  ]
};
