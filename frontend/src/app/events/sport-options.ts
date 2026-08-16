import { sportCatalog } from '@sneat/extension-sportius-contract';
import { SportDescriptor } from './event.models';

export type SportOption = SportDescriptor & Readonly<{ label: string }>;

// Temporary English presentation adapter. Stable IDs and translation keys are
// owned by the published Sportius contract above, not repeated here.
const englishByLabelKey: Readonly<Record<string, string>> = {
  'sportius.sport.basketball': 'Basketball',
  'sportius.sport.chess': 'Chess',
  'sportius.sport.football': 'Football',
  'sportius.sport.gaelic_games': 'Gaelic games',
  'sportius.sport.hockey': 'Hockey',
  'sportius.sport.multi_sport': 'Multi-sport',
  'sportius.sport.running': 'Running',
  'sportius.sport.rugby': 'Rugby',
  'sportius.sport.swimming': 'Swimming',
  'sportius.sport.table_tennis': 'Table tennis',
  'sportius.sport.tennis': 'Tennis',
  'sportius.sport.volleyball': 'Volleyball',
  'sportius.sport.other': 'Other sport',
};

export function sportOptions(descriptors: readonly SportDescriptor[]): readonly SportOption[] {
  const byKey = new Map(descriptors.map((descriptor) => [descriptor.key, descriptor]));
  if (byKey.size !== descriptors.length || descriptors.length !== sportCatalog.length)
    throw new Error('Sport catalogue does not match the published Sportius contract.');
  return sportCatalog.map((provider) => {
    const descriptor = byKey.get(provider.id);
    const label = englishByLabelKey[provider.labelKey];
    if (
      !descriptor ||
      descriptor.labelKey !== provider.labelKey ||
      Boolean(descriptor.allowsOther) !== (provider.id === 'other') ||
      !label
    )
      throw new Error('Sport catalogue does not match the published Sportius contract.');
    return { ...descriptor, label };
  });
}
