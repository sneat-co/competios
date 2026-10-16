export type RouteManifest = Readonly<{
  defaultLocale: string;
  sections: readonly string[];
}>;

export function redirectRules(manifest: RouteManifest): string;

export function loadGames(): Promise<typeof import("../src/games")>;
