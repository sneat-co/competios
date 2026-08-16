import { inject } from '@angular/core';
import { ResolveFn } from '@angular/router';
import { EVENT_API } from './event-api.service';
import { TournamentActivityDescriptor } from './event.models';
import { SportOption, sportOptions } from './sport-options';

export type EventCreateDescriptors = Readonly<{
  sports: readonly SportOption[];
  activities: readonly TournamentActivityDescriptor[];
}>;

/** Prefetch sports/activities so SSR and first paint already have select options. */
export const eventCreateDescriptorsResolver: ResolveFn<EventCreateDescriptors> = async () => {
  const api = inject(EVENT_API);
  try {
    const [sports, activities] = await Promise.all([api.sports(), api.activities()]);
    return { sports: sportOptions(sports), activities };
  } catch {
    // Component falls back to a client reload and surfaces descriptorsError.
    return { sports: [], activities: [] };
  }
};
