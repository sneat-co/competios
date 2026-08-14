export type AngularBuildMetadata = Readonly<{
  initialNames: readonly string[];
  serverNames: readonly string[];
  gzipBytes: number;
  revision: string;
}>;

export function calculateAngularBuildMetadata(
  index: string,
  browserAssets: ReadonlyMap<string, Uint8Array>,
  serverAssets: ReadonlyMap<string, Uint8Array>,
): AngularBuildMetadata;
