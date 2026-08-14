export type EventKind = 'sport' | 'other';
export type EntryKind = 'individual' | 'pair' | 'team';
export type RegistrationMode = 'direct' | 'book-online';

export type SportDescriptor = Readonly<{ key: string; label: string; allowsOther?: boolean }>;
export type ParticipationOffer = Readonly<{ offerID: string; version: number; amountMinor: number; currency: string; registrationMode: RegistrationMode }>;
export type TournamentProjection = Readonly<{ id: string; slug: string; name: string; entryKind: EntryKind; format: string; capacity: number; admission: string; offer: ParticipationOffer; status: string }>;
export type EventProjection = Readonly<{ id: string; slug: string; name: string; description: string; kind: EventKind; sport?: string; otherSport?: string; tags?: readonly string[]; status: string; tournaments: readonly TournamentProjection[] }>;
export type CreateTournamentRequest = Readonly<{ name: string; slug: string; entryKind: EntryKind; format: string; capacity: number; admission: string; amountMinor: number; currency: string; registrationMode: RegistrationMode }>;
export type CreateEventRequest = Readonly<{ name: string; slug: string; description: string; kind: EventKind; sportKey?: string; otherSport?: string; tags?: readonly string[]; primaryTournament: CreateTournamentRequest }>;
