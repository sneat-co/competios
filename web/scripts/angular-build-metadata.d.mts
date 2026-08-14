export type AngularBuildMetadata = Readonly<{
  initialNames: readonly string[];
  gzipBytes: number;
  revision: string;
}>;

export function calculateAngularBuildMetadata(
  index: string,
  assets: ReadonlyMap<string, Uint8Array>,
): AngularBuildMetadata;
