import { FulfilmentMode } from './event.models';

/**
 * The two registration fulfilment modes the Event API accepts, with the one
 * rule the server enforces: a positive participation price is always fulfilled
 * through Book Online, so `direct` is only offered for a free Tournament. Both
 * organiser forms read this list rather than each spelling out its own.
 */
export const FULFILMENT_MODE_OPTIONS: readonly Readonly<{
  value: FulfilmentMode;
  label: string;
  freeOnly: boolean;
}>[] = [
  {
    value: 'direct',
    label: 'Direct — the organiser handles entry outside Competios',
    freeOnly: true,
  },
  {
    value: 'book-online',
    label: 'Book Online — Competios books the place',
    freeOnly: false,
  },
];

/**
 * The mode that will actually be submitted. A positive price forces
 * `book-online` no matter which option is currently selected, mirroring
 * `competios.ValidateParticipationOffer`.
 */
export function effectiveFulfilmentMode(
  selected: FulfilmentMode,
  amountMinor: number,
): FulfilmentMode {
  return amountMinor > 0 ? 'book-online' : selected;
}
