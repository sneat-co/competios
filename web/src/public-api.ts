import type {
  PublicCatalogueProjection,
  PublicCompetitionProjection,
  PublicEditionProjection,
  PublicDocument,
  PublicSeriesProjection,
} from "./contracts";
import {
  requireActivityDescriptors,
  requireEventList,
  requireEventProjection,
  requireEventRoute,
  requireSportDescriptors,
  requireTournamentDetail,
  validCanonicalEventPath,
  validCanonicalTournamentPath,
  type EventProjection,
  type EventRouteProjection,
  type SportDescriptor,
  type TournamentActivityDescriptor,
  type TournamentDetailProjection,
} from "./event-projections";

export type ApiBinding = { fetch(request: Request): Promise<Response> };

export class PublicNotFoundError extends Error {}
export class PublicProjectionUnavailableError extends Error {}

const SLUG = /^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$/;

export function validSlug(value: string): boolean {
  return SLUG.test(value);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function hasRevision(value: unknown): value is { revision: string } {
  return (
    isRecord(value) &&
    typeof value.revision === "string" &&
    value.revision.length > 0 &&
    value.revision.length <= 128
  );
}

function requireProjection<T>(
  value: unknown,
  kind: "catalogue" | "series" | "edition" | "competition",
): T {
  if (!hasRevision(value))
    throw new PublicProjectionUnavailableError(`invalid ${kind} projection`);
  const record = value as Record<string, unknown>;
  if (kind === "catalogue") {
    if (!Array.isArray(record.series) || !Array.isArray(record.competitions))
      throw new PublicProjectionUnavailableError(
        "invalid catalogue projection",
      );
  } else if (
    typeof record.slug !== "string" ||
    !validSlug(record.slug) ||
    typeof record.title !== "string"
  ) {
    throw new PublicProjectionUnavailableError(`invalid ${kind} projection`);
  }
  return record as T;
}

function requireDocument(value: unknown): PublicDocument {
  if (
    !isRecord(value) ||
    typeof value.version !== "string" ||
    !/^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(value.version) ||
    typeof value.title !== "string" ||
    value.title.length === 0 ||
    value.title.length > 160 ||
    !Array.isArray(value.blocks) ||
    value.blocks.length < 1 ||
    value.blocks.length > 16 ||
    value.blocks.some(
      (block) =>
        typeof block !== "string" || block.length === 0 || block.length > 2000,
    )
  )
    throw new PublicProjectionUnavailableError("invalid public document");
  return {
    version: value.version,
    title: value.title,
    blocks: value.blocks as string[],
  };
}

export class PublicApi {
  readonly #binding: ApiBinding;

  constructor(binding: ApiBinding) {
    this.#binding = binding;
  }

  async #get<T>(
    request: Request,
    path: string,
    kind: "catalogue" | "series" | "edition" | "competition",
  ): Promise<T> {
    return requireProjection<T>(await this.#json(request, path), kind);
  }

  async #json(request: Request, path: string): Promise<unknown> {
    const upstream = new URL(path, "https://competios.internal");
    const headers = new Headers({ accept: "application/json" });
    const requestID = request.headers.get("cf-ray");
    if (requestID) headers.set("x-request-id", requestID);
    let response: Response;
    try {
      response = await this.#binding.fetch(
        new Request(upstream, { method: "GET", headers }),
      );
    } catch {
      throw new PublicProjectionUnavailableError(
        "public projection unavailable",
      );
    }
    if (response.status === 404) throw new PublicNotFoundError();
    if (!response.ok)
      throw new PublicProjectionUnavailableError(
        "public projection unavailable",
      );
    const contentType = response.headers.get("content-type") ?? "";
    if (!contentType.toLowerCase().includes("application/json"))
      throw new PublicProjectionUnavailableError(
        "public projection unavailable",
      );
    let body: unknown;
    try {
      body = await response.json();
    } catch {
      throw new PublicProjectionUnavailableError(
        "public projection unavailable",
      );
    }
    return body;
  }

  catalogue(request: Request): Promise<PublicCatalogueProjection> {
    return this.#get(request, "/v1/public/catalogue", "catalogue");
  }

  series(request: Request, slug: string): Promise<PublicSeriesProjection> {
    if (!validSlug(slug)) throw new PublicNotFoundError();
    return this.#get(
      request,
      `/v1/public/series/${encodeURIComponent(slug)}`,
      "series",
    );
  }

  edition(
    request: Request,
    seriesSlug: string,
    editionSlug: string,
  ): Promise<PublicEditionProjection> {
    if (!validSlug(seriesSlug) || !validSlug(editionSlug))
      throw new PublicNotFoundError();
    return this.#get(
      request,
      `/v1/public/series/${encodeURIComponent(seriesSlug)}/editions/${encodeURIComponent(editionSlug)}`,
      "edition",
    );
  }

  competition(
    request: Request,
    slug: string,
  ): Promise<PublicCompetitionProjection> {
    if (!validSlug(slug)) throw new PublicNotFoundError();
    return this.#get(
      request,
      `/v1/public/competitions/${encodeURIComponent(slug)}`,
      "competition",
    );
  }

  async events(request: Request): Promise<readonly EventProjection[]> {
    try {
      return requireEventList(await this.#json(request, "/v1/public/events"));
    } catch (error) {
      if (
        error instanceof PublicNotFoundError ||
        error instanceof PublicProjectionUnavailableError
      )
        throw error;
      throw new PublicProjectionUnavailableError(
        "invalid Event catalogue projection",
      );
    }
  }

  async event(
    request: Request,
    canonicalPath: string,
  ): Promise<EventProjection> {
    if (!validCanonicalEventPath(canonicalPath))
      throw new PublicNotFoundError();
    try {
      return requireEventProjection(
        await this.#json(request, `/v1/public${canonicalPath}`),
      );
    } catch (error) {
      if (
        error instanceof PublicNotFoundError ||
        error instanceof PublicProjectionUnavailableError
      )
        throw error;
      throw new PublicProjectionUnavailableError("invalid Event projection");
    }
  }

  async tournament(
    request: Request,
    canonicalPath: string,
  ): Promise<TournamentDetailProjection> {
    if (!validCanonicalTournamentPath(canonicalPath))
      throw new PublicNotFoundError();
    try {
      return requireTournamentDetail(
        await this.#json(request, `/v1/public${canonicalPath}`),
      );
    } catch (error) {
      if (
        error instanceof PublicNotFoundError ||
        error instanceof PublicProjectionUnavailableError
      )
        throw error;
      throw new PublicProjectionUnavailableError(
        "invalid Tournament projection",
      );
    }
  }

  async sportDescriptors(
    request: Request,
  ): Promise<readonly SportDescriptor[]> {
    try {
      return requireSportDescriptors(
        await this.#json(request, "/v1/public/events/sport-descriptors"),
      );
    } catch (error) {
      if (
        error instanceof PublicNotFoundError ||
        error instanceof PublicProjectionUnavailableError
      )
        throw error;
      throw new PublicProjectionUnavailableError("invalid sport descriptors");
    }
  }

  async activityDescriptors(
    request: Request,
  ): Promise<readonly TournamentActivityDescriptor[]> {
    try {
      return requireActivityDescriptors(
        await this.#json(request, "/v1/public/events/activity-descriptors"),
      );
    } catch (error) {
      if (
        error instanceof PublicNotFoundError ||
        error instanceof PublicProjectionUnavailableError
      )
        throw error;
      throw new PublicProjectionUnavailableError(
        "invalid activity descriptors",
      );
    }
  }

  async eventRoute(
    request: Request,
    rawPath: string,
  ): Promise<EventRouteProjection> {
    if (rawPath.length < 2 || rawPath.length > 512 || !rawPath.startsWith("/"))
      throw new PublicNotFoundError();
    const token = base64url(rawPath);
    const upstream = new URL(
      `/v1/public/event-routes/${token}`,
      "https://competios.internal",
    );
    let response: Response;
    try {
      response = await this.#binding.fetch(
        new Request(upstream, {
          method: "GET",
          headers: { accept: "application/json" },
          redirect: "manual",
        }),
      );
    } catch {
      throw new PublicProjectionUnavailableError("Event route unavailable");
    }
    if (response.status === 404) throw new PublicNotFoundError();
    if (response.status === 308) {
      const location = response.headers.get("location");
      if (!location)
        throw new PublicProjectionUnavailableError(
          "invalid Event route projection",
        );
      const canonicalPath = new URL(location, upstream).pathname;
      try {
        return requireEventRoute({ canonicalPath, alias: true });
      } catch {
        throw new PublicProjectionUnavailableError(
          "invalid Event route projection",
        );
      }
    }
    if (
      !response.ok ||
      !(response.headers.get("content-type") ?? "")
        .toLowerCase()
        .includes("application/json")
    ) {
      throw new PublicProjectionUnavailableError("Event route unavailable");
    }
    try {
      return requireEventRoute(await response.json());
    } catch {
      throw new PublicProjectionUnavailableError(
        "invalid Event route projection",
      );
    }
  }

  async document(request: Request, path: string): Promise<PublicDocument> {
    const upstream = new URL(path, "https://competios.internal");
    let response: Response;
    try {
      response = await this.#binding.fetch(
        new Request(upstream, { headers: { accept: "application/json" } }),
      );
    } catch {
      throw new PublicProjectionUnavailableError("public document unavailable");
    }
    if (response.status === 404) throw new PublicNotFoundError();
    if (
      !response.ok ||
      !(response.headers.get("content-type") ?? "")
        .toLowerCase()
        .includes("application/json")
    )
      throw new PublicProjectionUnavailableError("public document unavailable");
    try {
      return requireDocument(await response.json());
    } catch (error) {
      if (error instanceof PublicProjectionUnavailableError) throw error;
      throw new PublicProjectionUnavailableError("public document unavailable");
    }
  }

  applicationPrivacyNotice(
    request: Request,
    seriesSlug: string,
    version: string,
  ): Promise<PublicDocument> {
    if (
      !validSlug(seriesSlug) ||
      !/^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(version)
    )
      throw new PublicNotFoundError();
    return this.document(
      request,
      `/v1/public/series/${encodeURIComponent(seriesSlug)}/application-privacy-notices/${encodeURIComponent(version)}`,
    );
  }

  currentApplicationPrivacyNotice(
    request: Request,
    seriesSlug: string,
  ): Promise<PublicDocument> {
    if (!validSlug(seriesSlug)) throw new PublicNotFoundError();
    return this.document(
      request,
      `/v1/public/series/${encodeURIComponent(seriesSlug)}/application-privacy-notices/current`,
    );
  }

  participationRequirements(
    request: Request,
    seriesSlug: string,
    editionSlug: string,
    version: string,
  ): Promise<PublicDocument> {
    if (
      !validSlug(seriesSlug) ||
      !validSlug(editionSlug) ||
      !/^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(version)
    )
      throw new PublicNotFoundError();
    return this.document(
      request,
      `/v1/public/series/${encodeURIComponent(seriesSlug)}/editions/${encodeURIComponent(editionSlug)}/participation-requirements/${encodeURIComponent(version)}`,
    );
  }

  async alias(request: Request, slug: string): Promise<string> {
    if (!validSlug(slug)) throw new PublicNotFoundError();
    const response = await this.#binding.fetch(
      new Request(
        new URL(
          `/v1/public/competition-aliases/${encodeURIComponent(slug)}`,
          "https://competios.internal",
        ),
        { headers: { accept: "application/json" } },
      ),
    );
    if (response.status === 404) throw new PublicNotFoundError();
    if (!response.ok)
      throw new PublicProjectionUnavailableError(
        "public projection unavailable",
      );
    const body: unknown = await response.json();
    if (
      !isRecord(body) ||
      typeof body.canonicalSlug !== "string" ||
      !validSlug(body.canonicalSlug)
    )
      throw new PublicProjectionUnavailableError("invalid alias projection");
    return body.canonicalSlug;
  }
}

function base64url(value: string): string {
  let binary = "";
  for (const byte of new TextEncoder().encode(value))
    binary += String.fromCharCode(byte);
  return btoa(binary)
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replace(/=+$/, "");
}
