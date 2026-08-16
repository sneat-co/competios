import type { FirebaseApp } from "firebase/app";
import type { Auth, User } from "firebase/auth";
import type { ClientConfiguration } from "./contracts";

declare global {
  interface Window {
    competiosAuthBoundary?: {
      requireHeaders(): Promise<Record<string, string>>;
      requireSubject?(): Promise<string>;
    };
  }
}

type Draft = Record<string, string | boolean> & { submissionKey: string };

export type Commitment = Readonly<{
  editionSlug: string;
  state: string;
  termsVersion?: string;
  termsDocumentTarget?: Readonly<{ kind: "edition-participation-requirements"; seriesSlug: string; editionSlug: string; documentVersion: string }>;
}>;

export type CreatorApplication = Readonly<{
  creatorID: string;
  state: string;
  seriesVersion: number;
  submittedEditionSlug: string;
  commitment: Commitment;
  profile: Readonly<{ displayName: string; coarseRegion?: string; category?: string; primary: Readonly<{ platform: string; url: string }> }>;
  listingConsent: boolean;
  metricsConsent: boolean;
  publiclyHidden: boolean;
}>;

export type ReviewerApplication = Readonly<{
  creatorID: string;
  state: string;
  seriesVersion: number;
  submittedEditionSlug: string;
  commitment: Commitment;
  displayName: string;
  primary: Readonly<{ platform: string; url: string }>;
  coarseRegion?: string;
  category?: string;
  contact?: string;
  motivation?: string;
  qualifierPlan?: string;
  listingConsent?: boolean;
  metricsConsent?: boolean;
  publiclyHidden?: boolean;
  reviewerNotes?: string;
  declineReason?: string;
}>;

type ReviewerQueue = Readonly<{
  revision: string;
  applications: readonly ReviewerApplication[];
  nextCursor?: string;
}>;

type OrganiserOperationOption = Readonly<{ action: "qualify-champion" | "correct-qualified-roster" | "lock-qualified-roster" | "lock-bracket" | "launch-contest"; label: string; selectionHandle: string }>;
type OrganiserOperationsWorkspace = Readonly<{ competitionVersion: number; options: readonly OrganiserOperationOption[] }>;

type Authentication = Readonly<{
  auth: Auth;
  signIn(): Promise<User>;
  appCheckToken?: () => Promise<string>;
}>;

let authPromise: Promise<Authentication> | undefined;

async function authentication(): Promise<Authentication> {
  if (!authPromise) {
    authPromise = (async () => {
      const response = await fetch("/api/v1/public/client-config", { headers: { accept: "application/json" } });
      if (!response.ok) throw new Error("Sign-in is temporarily unavailable.");
      const configuration = await response.json() as ClientConfiguration;
      if (!configuration.firebase) throw new Error("Sign-in is not configured yet.");
      const [firebaseApp, firebaseAuth] = await Promise.all([import("firebase/app"), import("firebase/auth")]);
      const app = firebaseApp.getApps()[0] ?? firebaseApp.initializeApp(configuration.firebase);
      const auth = firebaseAuth.getAuth(app);
      const appCheckToken = configuration.appCheck ? lazyAppCheckToken(app, configuration.appCheck.siteKey) : undefined;
      const result: Authentication = {
        auth,
        signIn: async () => (await firebaseAuth.signInWithPopup(auth, new firebaseAuth.GoogleAuthProvider())).user,
      };
      return appCheckToken ? { ...result, appCheckToken } : result;
    })();
  }
  return authPromise!;
}

function lazyAppCheckToken(app: FirebaseApp, siteKey: string): () => Promise<string> {
  let appCheckPromise: Promise<import("firebase/app-check").AppCheck> | undefined;
  return async () => {
    appCheckPromise ??= import("firebase/app-check").then((firebaseAppCheck) => firebaseAppCheck.initializeAppCheck(app, {
      provider: new firebaseAppCheck.ReCaptchaV3Provider(siteKey),
      isTokenAutoRefreshEnabled: false,
    }));
    const [firebaseAppCheck, appCheck] = await Promise.all([import("firebase/app-check"), appCheckPromise]);
    return (await firebaseAppCheck.getToken(appCheck)).token;
  };
}

async function protectedHeaders(json = false, idempotencyKey?: string, expectedVersion?: number): Promise<Headers> {
  const authenticationState = await authentication();
  const user = authenticationState.auth.currentUser ?? await authenticationState.signIn();
  const [token, appCheckToken] = await Promise.all([user.getIdToken(), authenticationState.appCheckToken?.()]);
  const headers = new Headers({ accept: "application/json", authorization: `Bearer ${token}` });
  if (appCheckToken) headers.set("x-firebase-appcheck", appCheckToken);
  if (json) headers.set("content-type", "application/json");
  if (idempotencyKey) headers.set("idempotency-key", idempotencyKey);
  if (expectedVersion) headers.set("if-match", `"v${expectedVersion}"`);
  return headers;
}

// Angular organiser and participant routes reuse this one lazy Firebase/App
// Check boundary. Nothing authenticates merely by viewing or filling a draft.
async function angularAuthHeaders(): Promise<Record<string, string>> {
  const headers = await protectedHeaders();
  return Object.fromEntries(headers.entries());
}

async function angularAuthSubject(): Promise<string> {
  const authenticationState = await authentication();
  const user = authenticationState.auth.currentUser ?? (await authenticationState.signIn());
  return user.uid;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function nonEmptyString(value: unknown): value is string {
  return typeof value === "string" && value.length > 0;
}

export function decodeCreatorApplication(value: unknown): CreatorApplication | undefined {
  if (!isRecord(value) || !nonEmptyString(value.creatorID) || !nonEmptyString(value.state) || !Number.isSafeInteger(value.seriesVersion) || (value.seriesVersion as number) < 1 || !nonEmptyString(value.submittedEditionSlug)) return undefined;
  if (value.reviewerNotes !== undefined || value.declineReason !== undefined || value.contact !== undefined || value.motivation !== undefined || value.qualifierPlan !== undefined) return undefined;
  const commitment = decodeCommitment(value.commitment);
  const profile = decodeCreatorProfile(value.profile);
  if (!commitment || !profile || typeof value.listingConsent !== "boolean" || typeof value.metricsConsent !== "boolean" || typeof value.publiclyHidden !== "boolean") return undefined;
  return { creatorID: value.creatorID, state: value.state, seriesVersion: value.seriesVersion as number, submittedEditionSlug: value.submittedEditionSlug, commitment, profile, listingConsent: value.listingConsent, metricsConsent: value.metricsConsent, publiclyHidden: value.publiclyHidden };
}

function decodeCreatorProfile(value: unknown): CreatorApplication["profile"] | undefined {
  if (!isRecord(value) || !nonEmptyString(value.displayName) || !isRecord(value.primary) || !nonEmptyString(value.primary.platform) || !nonEmptyString(value.primary.url)) return undefined;
  if ((value.coarseRegion !== undefined && typeof value.coarseRegion !== "string") || (value.category !== undefined && typeof value.category !== "string")) return undefined;
  return { displayName: value.displayName, primary: { platform: value.primary.platform, url: value.primary.url }, ...(typeof value.coarseRegion === "string" ? { coarseRegion: value.coarseRegion } : {}), ...(typeof value.category === "string" ? { category: value.category } : {}) };
}

function decodeCommitment(value: unknown): Commitment | undefined {
  if (!isRecord(value) || !nonEmptyString(value.editionSlug) || !nonEmptyString(value.state) || (value.termsVersion !== undefined && typeof value.termsVersion !== "string")) return undefined;
  const termsDocumentTarget = value.termsDocumentTarget;
  if (termsDocumentTarget !== undefined && (!isRecord(termsDocumentTarget) || termsDocumentTarget.kind !== "edition-participation-requirements" || !nonEmptyString(termsDocumentTarget.seriesSlug) || !nonEmptyString(termsDocumentTarget.editionSlug) || !nonEmptyString(termsDocumentTarget.documentVersion) || termsDocumentTarget.editionSlug !== value.editionSlug || termsDocumentTarget.documentVersion !== value.termsVersion)) return undefined;
  if (value.state === "invited" && termsDocumentTarget === undefined) return undefined;
  const target = isRecord(termsDocumentTarget) ? { kind: "edition-participation-requirements" as const, seriesSlug: termsDocumentTarget.seriesSlug as string, editionSlug: termsDocumentTarget.editionSlug as string, documentVersion: termsDocumentTarget.documentVersion as string } : undefined;
  return { editionSlug: value.editionSlug, state: value.state, ...(typeof value.termsVersion === "string" ? { termsVersion: value.termsVersion } : {}), ...(target ? { termsDocumentTarget: target } : {}) };
}

export function decodeReviewerApplication(value: unknown): ReviewerApplication | undefined {
  if (!isRecord(value) || !nonEmptyString(value.creatorID) || !nonEmptyString(value.state) || !Number.isSafeInteger(value.seriesVersion) || (value.seriesVersion as number) < 1 || !nonEmptyString(value.submittedEditionSlug) || !nonEmptyString(value.displayName) || !isRecord(value.primary) || !nonEmptyString(value.primary.platform) || !nonEmptyString(value.primary.url)) return undefined;
  for (const field of ["coarseRegion", "category", "contact", "motivation", "qualifierPlan", "reviewerNotes", "declineReason"] as const) {
    if (value[field] !== undefined && typeof value[field] !== "string") return undefined;
  }
  for (const field of ["listingConsent", "metricsConsent", "publiclyHidden"] as const) {
    if (value[field] !== undefined && typeof value[field] !== "boolean") return undefined;
  }
  const commitment = decodeCommitment(value.commitment);
  if (!commitment) return undefined;
  return {
    creatorID: value.creatorID,
    state: value.state,
    seriesVersion: value.seriesVersion as number,
    submittedEditionSlug: value.submittedEditionSlug,
    commitment,
    displayName: value.displayName,
    primary: { platform: value.primary.platform, url: value.primary.url },
    ...(typeof value.coarseRegion === "string" ? { coarseRegion: value.coarseRegion } : {}),
    ...(typeof value.category === "string" ? { category: value.category } : {}),
    ...(typeof value.contact === "string" ? { contact: value.contact } : {}),
    ...(typeof value.motivation === "string" ? { motivation: value.motivation } : {}),
    ...(typeof value.qualifierPlan === "string" ? { qualifierPlan: value.qualifierPlan } : {}),
    ...(typeof value.listingConsent === "boolean" ? { listingConsent: value.listingConsent } : {}),
    ...(typeof value.metricsConsent === "boolean" ? { metricsConsent: value.metricsConsent } : {}),
    ...(typeof value.publiclyHidden === "boolean" ? { publiclyHidden: value.publiclyHidden } : {}),
    ...(typeof value.reviewerNotes === "string" ? { reviewerNotes: value.reviewerNotes } : {}),
    ...(typeof value.declineReason === "string" ? { declineReason: value.declineReason } : {}),
  };
}

function reviewerQueue(value: unknown): ReviewerQueue | undefined {
  if (!isRecord(value) || !nonEmptyString(value.revision) || !Array.isArray(value.applications) || (value.nextCursor !== undefined && typeof value.nextCursor !== "string")) return undefined;
  const applications = value.applications.map(decodeReviewerApplication);
  if (applications.some((application) => !application)) return undefined;
  return { revision: value.revision, applications: applications as ReviewerApplication[], ...(value.nextCursor ? { nextCursor: value.nextCursor } : {}) };
}

function organiserOperationsWorkspace(raw: unknown): OrganiserOperationsWorkspace | undefined {
  if (!isRecord(raw) || !Number.isSafeInteger(raw.competitionVersion) || (raw.competitionVersion as number) < 1 || !Array.isArray(raw.options) || raw.options.length > 100) return undefined;
  const actions = new Set(["qualify-champion", "correct-qualified-roster", "lock-qualified-roster", "lock-bracket", "launch-contest"]);
  const handles = new Set<string>();
  const options: OrganiserOperationOption[] = [];
  for (const value of raw.options) {
    if (!isRecord(value) || !nonEmptyString(value.action) || !actions.has(value.action) || !nonEmptyString(value.label) || value.label.length > 160 || value.label.trim() !== value.label || /[\u0000-\u001f\u007f]/.test(value.label) || !nonEmptyString(value.selectionHandle) || !/^ops1\.[A-Za-z0-9_-]{16,256}$/.test(value.selectionHandle) || handles.has(value.selectionHandle)) return undefined;
    handles.add(value.selectionHandle);
    options.push({ action: value.action as OrganiserOperationOption["action"], label: value.label, selectionHandle: value.selectionHandle });
  }
  return { competitionVersion: raw.competitionVersion as number, options };
}

async function errorMessage(response: Response, fallback: string): Promise<string> {
  const body: unknown = await response.json().catch(() => undefined);
  if (isRecord(body) && isRecord(body.error) && nonEmptyString(body.error.message)) return body.error.message;
  return fallback;
}

function stateLabel(value: string): string {
  const words = value.replaceAll("_", "-").split("-").filter(Boolean);
  return words.map((word) => word[0]?.toUpperCase() + word.slice(1)).join(" ") || "Unknown";
}

function textElement<K extends keyof HTMLElementTagNameMap>(tag: K, text: string, className?: string): HTMLElementTagNameMap[K] {
  const element = document.createElement(tag);
  element.textContent = text;
  if (className) element.className = className;
  return element;
}

function commandKey(control: HTMLElement): string {
  control.dataset.commandKey ||= crypto.randomUUID();
  return control.dataset.commandKey;
}

function draftKey(form: HTMLFormElement): string {
  return `competios:creator-application:${form.dataset.series}:${form.dataset.edition}`;
}

function newSubmissionKey(): string {
  return crypto.randomUUID();
}

function readDraft(form: HTMLFormElement): Draft {
  const data: Draft = { submissionKey: newSubmissionKey() };
  for (const element of Array.from(form.elements)) {
    if (!(element instanceof HTMLInputElement || element instanceof HTMLTextAreaElement || element instanceof HTMLSelectElement) || !element.name) continue;
    data[element.name] = element instanceof HTMLInputElement && element.type === "checkbox" ? element.checked : element.value;
  }
  const existing = loadDraft(form);
  if (existing?.submissionKey) data.submissionKey = existing.submissionKey;
  return data;
}

function loadDraft(form: HTMLFormElement): Draft | undefined {
  try {
    const key = draftKey(form);
    const value = localStorage.getItem(key);
    if (!value) return undefined;
    const parsed: unknown = JSON.parse(value);
    return typeof parsed === "object" && parsed !== null && typeof (parsed as { submissionKey?: unknown }).submissionKey === "string" ? parsed as Draft : undefined;
  } catch {
    return undefined;
  }
}

function saveDraft(form: HTMLFormElement): Draft {
  const draft = readDraft(form);
  try {
    localStorage.setItem(draftKey(form), JSON.stringify(draft));
  } catch {
    // A private browser may deny local storage. The filled form still remains
    // usable for this page view and is never sent before submit.
  }
  return draft;
}

function exactMetricValue(value: string | boolean | undefined): number {
	if (typeof value !== "string" || !/^(?:0|[1-9][0-9]*)$/.test(value)) throw new Error("Enter a whole, non-negative metric value.");
	const parsed = Number(value);
	if (!Number.isSafeInteger(parsed) || parsed < 0) throw new Error("Enter a whole metric value within the supported range.");
	return parsed;
}

function restoreDraft(form: HTMLFormElement): void {
  const draft = loadDraft(form);
  if (!draft) return;
  for (const element of Array.from(form.elements)) {
    if (!(element instanceof HTMLInputElement || element instanceof HTMLTextAreaElement || element instanceof HTMLSelectElement) || !element.name) continue;
    const value = draft[element.name];
    if (element instanceof HTMLInputElement && element.type === "checkbox") element.checked = value === true;
    else if (typeof value === "string") element.value = value;
  }
}

function status(container: HTMLElement, message: string, kind: "working" | "error" | "success", selector = "[data-form-status]"): void {
  const target = container.querySelector<HTMLElement>(selector);
  if (!target) return;
  target.textContent = message;
  target.dataset.kind = kind;
}

async function submit(form: HTMLFormElement): Promise<void> {
  const series = form.dataset.series ?? "";
  const edition = form.dataset.edition ?? "";
  if (!series || !edition) {
    status(form, "This application link is invalid.", "error");
    return;
  }
  const draft = saveDraft(form);
  const button = form.querySelector<HTMLButtonElement>('button[type="submit"]');
  if (button) button.disabled = true;
  try {
    status(form, "Sign in to submit this saved draft…", "working");
    const { submissionKey, audienceMetricType, audienceCount, monthlyViews, ...application } = draft;
    if (audienceMetricType !== "subscribers" && audienceMetricType !== "followers") throw new Error("Choose whether this is a subscriber or follower count.");
    const initialMetrics = [
      { type: audienceMetricType, exactValue: exactMetricValue(audienceCount) },
      { type: "monthly-views", exactValue: exactMetricValue(monthlyViews) },
    ];
    const headers = await protectedHeaders(true, submissionKey);
    status(form, "Submitting your application…", "working");
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/creator-applications`, {
      method: "POST",
      headers,
      body: JSON.stringify({ editionSlug: edition, ...application, initialMetrics }),
    });
    if (!response.ok) {
      throw new Error(await errorMessage(response, "Your application could not be submitted. The draft is still saved."));
    }
    try {
      localStorage.removeItem(draftKey(form));
    } catch {
      // Submission succeeded; inability to clear a disabled store is harmless.
    }
    form.reset();
    status(form, "Application submitted. Opening your private status…", "success");
    window.location.assign(`/series/${encodeURIComponent(series)}/my-application?edition=${encodeURIComponent(edition)}`);
  } catch (error) {
    status(form, error instanceof Error ? error.message : "Submission failed. The draft is still saved.", "error");
  } finally {
    if (button) button.disabled = false;
  }
}

function validSlug(value: string): boolean {
  return /^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$/.test(value);
}

function protectedStatus(container: HTMLElement, message: string, kind: "working" | "error" | "success"): void {
  status(container, message, kind, "[data-protected-status]");
}

function isUninvited(state: string | undefined): boolean {
  return !state || state === "none";
}

export function selectedCommitment(application: Pick<CreatorApplication, "commitment">): Commitment {
  return application.commitment;
}

export function creatorCommitmentAction(state: string | undefined): "accept" | "decline" | "confirm" | undefined {
  switch (state) {
    case "invited": return "accept";
    case "accepted": return "confirm";
    default: return undefined;
  }
}

function commitmentLabel(state: string | undefined): string {
  return isUninvited(state) ? "Not invited" : stateLabel(state!);
}

function participationRequirementsHref(target: NonNullable<Commitment["termsDocumentTarget"]>): string | undefined {
  if (!validSlug(target.seriesSlug) || !validSlug(target.editionSlug) || !/^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(target.documentVersion)) return undefined;
  return `/series/${encodeURIComponent(target.seriesSlug)}/editions/${encodeURIComponent(target.editionSlug)}/participation-requirements/${encodeURIComponent(target.documentVersion)}`;
}

function appendChildren(parent: HTMLElement, ...children: readonly (HTMLElement | Text)[]): void {
  for (const child of children) parent.appendChild(child);
}

function applicationFacts(application: Pick<CreatorApplication, "state" | "submittedEditionSlug" | "commitment">): HTMLDListElement {
  const commitment = selectedCommitment(application);
  const facts = document.createElement("dl");
  facts.className = "facts";
  const values: readonly [string, string][] = [
    ["Application", stateLabel(application.state)],
    ["Edition", stateLabel(commitment.editionSlug)],
    ["Participation", commitmentLabel(commitment.state)],
  ];
  for (const [term, description] of values) appendChildren(facts, textElement("dt", term), textElement("dd", description));
  return facts;
}

async function applicationCommand(panel: HTMLElement, application: CreatorApplication, action: "accept" | "decline" | "confirm" | "withdraw", control: HTMLElement): Promise<void> {
  const series = panel.dataset.series ?? "";
  const edition = selectedCommitment(application).editionSlug;
  if (!validSlug(series) || !validSlug(edition)) throw new Error("This application link is invalid.");
  const withdraw = action === "withdraw";
  const path = withdraw
    ? `/api/v1/series/${encodeURIComponent(series)}/creator-applications/me/withdraw`
    : `/api/v1/series/${encodeURIComponent(series)}/creator-applications/${encodeURIComponent(application.creatorID)}/commitments/${encodeURIComponent(edition)}/${action}`;
  const response = await fetch(path, {
    method: "POST",
    headers: await protectedHeaders(true, commandKey(control), application.seriesVersion),
    body: JSON.stringify({ expectedVersion: application.seriesVersion }),
  });
  if (!response.ok) throw new Error(await errorMessage(response, `The ${action} action could not be completed.`));
}

function applicationActions(panel: HTMLElement, application: CreatorApplication, reload: () => Promise<void>): HTMLElement {
  const actions = document.createElement("div");
  actions.className = "protected-actions";
  const commitment = selectedCommitment(application);
  if (commitment?.state === "invited") {
    const acceptance = document.createElement("label");
    acceptance.className = "check";
    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    const link = commitment.termsDocumentTarget ? participationRequirementsHref(commitment.termsDocumentTarget) : undefined;
    appendChildren(acceptance, checkbox, document.createTextNode("I accept the "));
    if (link && commitment.termsDocumentTarget) {
      const terms = document.createElement("a");
      terms.href = link;
      terms.textContent = `participation requirements (${commitment.termsDocumentTarget.documentVersion})`;
      acceptance.appendChild(terms);
    } else {
      acceptance.appendChild(document.createTextNode("participation requirements in this invitation"));
    }
    acceptance.appendChild(document.createTextNode("."));
    const accept = textElement("button", "Accept invitation", "button");
    accept.type = "button";
    accept.disabled = true;
    checkbox.addEventListener("change", () => { accept.disabled = !checkbox.checked; });
    accept.addEventListener("click", () => void runApplicationCommand(panel, application, "accept", accept, reload));
    const decline = textElement("button", "Decline invitation", "button secondary");
    decline.type = "button";
    decline.addEventListener("click", () => void runApplicationCommand(panel, application, "decline", decline, reload));
    appendChildren(actions, acceptance, accept, decline);
  } else if (commitment?.state === "accepted") {
    const confirm = textElement("button", "Confirm participation", "button");
    confirm.type = "button";
    confirm.addEventListener("click", () => void runApplicationCommand(panel, application, "confirm", confirm, reload));
    actions.appendChild(confirm);
  }
  if (application.state !== "declined" && application.state !== "withdrawn") {
    const withdraw = textElement("button", "Withdraw application", "button danger");
    withdraw.type = "button";
    withdraw.addEventListener("click", () => void runApplicationCommand(panel, application, "withdraw", withdraw, reload));
    appendChildren(actions, withdraw);
  }
  return actions;
}

function inputField(labelText: string, name: string, value: string, required = false, type = "text"): HTMLLabelElement {
  const label = textElement("label", labelText) as HTMLLabelElement;
  const input = document.createElement("input");
  input.name = name;
  input.type = type;
  input.value = value;
  input.required = required;
  input.maxLength = name === "displayName" ? 80 : name === "channelURL" ? 500 : 80;
  if (name === "channelURL") input.inputMode = "url";
  label.appendChild(input);
  return label;
}

async function selfServiceCommand(panel: HTMLElement, application: CreatorApplication, path: string, body: Record<string, unknown>, control: HTMLButtonElement, message: string, reload: () => Promise<void>): Promise<void> {
  const series = panel.dataset.series ?? "";
  if (!validSlug(series)) throw new Error("This application link is invalid.");
  control.disabled = true;
  protectedStatus(panel, message, "working");
  try {
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/creator-applications/me/${path}`, {
      method: "POST",
      headers: await protectedHeaders(true, commandKey(control), application.seriesVersion),
      body: JSON.stringify({ expectedVersion: application.seriesVersion, ...body }),
    });
    if (!response.ok) throw new Error(await errorMessage(response, "Your change could not be saved."));
    delete control.dataset.commandKey;
    await reload();
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : "Your change could not be saved.", "error");
    control.disabled = false;
  }
}

function creatorSelfService(panel: HTMLElement, application: CreatorApplication, reload: () => Promise<void>): HTMLElement {
  const section = document.createElement("section");
  section.className = "self-service";
  section.appendChild(textElement("h2", "My public profile and metrics"));
  if (application.state === "declined" || application.state === "withdrawn") {
    section.appendChild(textElement("p", "This application is closed, so its public profile and metrics cannot be changed.", "meta"));
    return section;
  }
  if (application.publiclyHidden) section.appendChild(textElement("p", "An organiser has hidden this profile from public listings. You can still update your choices here.", "meta"));

  const profileForm = document.createElement("form");
  profileForm.className = "review-form";
  profileForm.appendChild(textElement("h3", "Public profile"));
  const profileFields = document.createElement("div");
  profileFields.className = "form-grid";
  appendChildren(profileFields,
    inputField("Public display name", "displayName", application.profile.displayName, true),
    inputField("Primary platform", "platform", application.profile.primary.platform, true),
    inputField("Primary channel URL", "channelURL", application.profile.primary.url, true, "url"),
    inputField("Country or broad region", "coarseRegion", application.profile.coarseRegion ?? ""),
    inputField("Content category", "category", application.profile.category ?? ""),
  );
  const profileButton = textElement("button", "Save public profile", "button secondary") as HTMLButtonElement;
  profileButton.type = "submit";
  appendChildren(profileForm, profileFields, profileButton);
  profileForm.addEventListener("submit", (event) => {
    event.preventDefault();
    if (!profileForm.reportValidity()) return;
    const values = new FormData(profileForm);
    void selfServiceCommand(panel, application, "profile", {
      displayName: values.get("displayName"), platform: values.get("platform"), channelURL: values.get("channelURL"), coarseRegion: values.get("coarseRegion"), category: values.get("category"),
    }, profileButton, "Saving your public profile…", reload);
  });

  const consentForm = document.createElement("form");
  consentForm.className = "review-form";
  consentForm.appendChild(textElement("h3", "Public listing choices"));
  const listing = document.createElement("input");
  listing.type = "checkbox";
  listing.name = "listingConsent";
  listing.checked = application.listingConsent;
  const metrics = document.createElement("input");
  metrics.type = "checkbox";
  metrics.name = "metricsConsent";
  metrics.checked = application.metricsConsent;
  const listingLabel = textElement("label", "Show my approved public profile in the creator directory.", "check") as HTMLLabelElement;
  listingLabel.insertBefore(listing, listingLabel.firstChild);
  const metricsLabel = textElement("label", "Show my consented primary-channel metrics with their source and verification label.", "check") as HTMLLabelElement;
  metricsLabel.insertBefore(metrics, metricsLabel.firstChild);
  const consentButton = textElement("button", "Save public listing choices", "button secondary") as HTMLButtonElement;
  consentButton.type = "submit";
  appendChildren(consentForm, listingLabel, metricsLabel, consentButton);
  consentForm.addEventListener("submit", (event) => {
    event.preventDefault();
    void selfServiceCommand(panel, application, "consents", { listingConsent: listing.checked, metricsConsent: metrics.checked }, consentButton, "Saving your listing choices…", reload);
  });

  const metricForm = document.createElement("form");
  metricForm.className = "review-form";
  metricForm.appendChild(textElement("h3", "Report current primary-channel metrics"));
  metricForm.appendChild(textElement("p", "These are creator-reported exact values. Competios records the time, your primary channel, and the unverified source label itself.", "meta"));
  const typeLabel = textElement("label", "Metric type") as HTMLLabelElement;
  const type = document.createElement("select");
  type.name = "type";
  for (const value of ["subscribers", "followers", "monthly-views"]) {
    const option = document.createElement("option");
    option.value = value;
    option.textContent = stateLabel(value);
    type.appendChild(option);
  }
  typeLabel.appendChild(type);
  const valueLabel = inputField("Exact value", "exactValue", "", true, "number");
  const exactValue = valueLabel.querySelector<HTMLInputElement>("input")!;
  exactValue.min = "0";
  exactValue.max = "9007199254740991";
  exactValue.step = "1";
  exactValue.inputMode = "numeric";
  const metricButton = textElement("button", "Report metric", "button secondary") as HTMLButtonElement;
  metricButton.type = "submit";
  appendChildren(metricForm, typeLabel, valueLabel, metricButton);
  metricForm.addEventListener("submit", (event) => {
    event.preventDefault();
    if (!metricForm.reportValidity()) return;
    let value: number;
    try { value = exactMetricValue(exactValue.value); } catch (error) {
      protectedStatus(panel, error instanceof Error ? error.message : "Enter a valid metric value.", "error");
      return;
    }
    void selfServiceCommand(panel, application, "metrics", { type: type.value, exactValue: value }, metricButton, "Recording your metric…", reload);
  });
  appendChildren(section, profileForm, consentForm, metricForm);
  return section;
}

async function runApplicationCommand(panel: HTMLElement, application: CreatorApplication, action: "accept" | "decline" | "confirm" | "withdraw", control: HTMLButtonElement, reload: () => Promise<void>): Promise<void> {
  control.disabled = true;
  protectedStatus(panel, `${stateLabel(action)} in progress…`, "working");
  try {
    await applicationCommand(panel, application, action, control);
    delete control.dataset.commandKey;
    await reload();
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : "The action failed.", "error");
    control.disabled = false;
  }
}

async function loadCreatorApplication(panel: HTMLElement): Promise<void> {
  const series = panel.dataset.series ?? "";
  const edition = panel.dataset.edition ?? "";
  if (!validSlug(series) || !validSlug(edition)) {
    protectedStatus(panel, "This application link is invalid.", "error");
    return;
  }
  const content = panel.querySelector<HTMLElement>("[data-protected-content]");
  const signIn = panel.querySelector<HTMLButtonElement>("[data-protected-sign-in]");
  if (!content) return;
  if (signIn) signIn.disabled = true;
  protectedStatus(panel, "Loading your private application…", "working");
  try {
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/creator-applications/me?edition=${encodeURIComponent(edition)}`, { headers: await protectedHeaders() });
    if (!response.ok) throw new Error(await errorMessage(response, response.status === 404 ? "No application was found for this account." : "Your application is temporarily unavailable."));
    const application = decodeCreatorApplication(await response.json());
    if (!application) throw new Error("The application response was incomplete.");
    const commitment = selectedCommitment(application);
    content.replaceChildren(applicationFacts(application), applicationActions(panel, application, () => loadCreatorApplication(panel)), creatorSelfService(panel, application, () => loadCreatorApplication(panel)));
    content.hidden = false;
    if (signIn) signIn.hidden = true;
    protectedStatus(panel, `Current status: ${commitment ? commitmentLabel(commitment.state) : stateLabel(application.state)}.`, "success");
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : "Your application is temporarily unavailable.", "error");
    if (signIn) signIn.disabled = false;
  }
}

function appendReviewerField(container: HTMLElement, label: string, value: string | undefined): void {
  if (!value) return;
  const row = document.createElement("p");
  appendChildren(row, textElement("strong", `${label}: `), document.createTextNode(value));
  container.appendChild(row);
}

function reviewTargets(state: string): readonly string[] {
  if (state === "submitted") return ["under-review", "declined"];
  if (state === "under-review") return ["shortlisted", "approved", "declined"];
  if (state === "shortlisted") return ["approved", "declined"];
  return [];
}

function reviewerCard(panel: HTMLElement, application: ReviewerApplication, reload: () => Promise<void>): HTMLElement {
  const card = document.createElement("article");
  card.className = "card review-card";
  card.dataset.state = application.state;
  const heading = textElement("h2", application.displayName);
  const commitment = application.commitment;
  const commitmentState = commitment.state;
  const badge = textElement("span", `${stateLabel(application.state)} · ${commitmentLabel(commitmentState)}`, "status");
  appendChildren(card, badge, heading, applicationFacts({ state: application.state, submittedEditionSlug: application.submittedEditionSlug, commitment }));
  appendReviewerField(card, "Platform", application.primary.platform);
  appendReviewerField(card, "Channel", application.primary.url);
  appendReviewerField(card, "Region", application.coarseRegion);
  appendReviewerField(card, "Category", application.category);
  appendReviewerField(card, "Private contact", application.contact);
  appendReviewerField(card, "Motivation", application.motivation);
  appendReviewerField(card, "Qualifier plan", application.qualifierPlan);
  appendReviewerField(card, "Existing reviewer notes", application.reviewerNotes);
  appendReviewerField(card, "Existing decline reason", application.declineReason);
  card.appendChild(textElement("p", `Public listing consent: ${application.listingConsent ? "Yes" : "No"} · public metrics consent: ${application.metricsConsent ? "Yes" : "No"}`, "meta"));

  const transitions = reviewTargets(application.state);
  if (transitions.length) {
    const form = document.createElement("form");
    form.className = "review-form";
    const notesLabel = textElement("label", "Private reviewer notes");
    const notes = document.createElement("textarea");
    notes.maxLength = 4000;
    notes.rows = 3;
    notes.value = application.reviewerNotes ?? "";
    notesLabel.appendChild(notes);
    const reasonLabel = textElement("label", "Decline reason (required only when declining)");
    const reason = document.createElement("textarea");
    reason.maxLength = 2000;
    reason.rows = 2;
    reason.value = application.declineReason ?? "";
    reasonLabel.appendChild(reason);
    const buttons = document.createElement("div");
    buttons.className = "protected-actions";
    for (const target of transitions) {
      const button = textElement("button", stateLabel(target), target === "declined" ? "button danger" : "button secondary");
      button.type = "button";
      button.addEventListener("click", () => {
        reason.required = target === "declined";
        void reviewApplication(panel, application, target, notes.value, reason.value, button, reload);
      });
      buttons.appendChild(button);
    }
    appendChildren(form, notesLabel, reasonLabel, buttons);
    card.appendChild(form);
  }

  if (application.state === "approved" && isUninvited(commitmentState)) {
    const invite = document.createElement("form");
    invite.className = "review-form";
    const label = textElement("label", "Participation requirements version");
    const version = document.createElement("input");
    version.required = true;
    version.maxLength = 128;
    version.placeholder = "crcc-season-1-participation-v1";
    label.appendChild(version);
    const button = textElement("button", "Invite creator", "button");
    button.type = "submit";
    appendChildren(invite, label, button);
    invite.addEventListener("submit", (event) => {
      event.preventDefault();
      if (!invite.reportValidity()) return;
      void commitmentCommand(panel, application, "invite", button, reload, version.value);
    });
    card.appendChild(invite);
  }
  const listing = textElement("button", application.publiclyHidden ? "Restore public listing" : "Hide from public listing", application.publiclyHidden ? "button secondary" : "button danger") as HTMLButtonElement;
  listing.type = "button";
  listing.addEventListener("click", () => void moderateListing(panel, application, !application.publiclyHidden, listing, reload));
  card.appendChild(listing);
  return card;
}

async function moderateListing(panel: HTMLElement, application: ReviewerApplication, hidden: boolean, control: HTMLButtonElement, reload: () => Promise<void>): Promise<void> {
  const series = panel.dataset.series ?? "";
  if (!validSlug(series)) {
    protectedStatus(panel, "This reviewer link is invalid.", "error");
    return;
  }
  control.disabled = true;
  protectedStatus(panel, `${hidden ? "Hiding" : "Restoring"} ${application.displayName}'s public listing…`, "working");
  try {
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/creator-applications/${encodeURIComponent(application.creatorID)}/public-listing`, {
      method: "POST",
      headers: await protectedHeaders(true, commandKey(control), application.seriesVersion),
      body: JSON.stringify({ expectedVersion: application.seriesVersion, hidden }),
    });
    if (!response.ok) throw new Error(await errorMessage(response, "This account does not have moderator authority."));
    delete control.dataset.commandKey;
    await reload();
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : "The public listing could not be changed.", "error");
    control.disabled = false;
  }
}

async function reviewApplication(panel: HTMLElement, application: ReviewerApplication, target: string, reviewerNotes: string, reason: string, control: HTMLButtonElement, reload: () => Promise<void>): Promise<void> {
  if (target === "declined" && !reason.trim()) {
    protectedStatus(panel, "A private decline reason is required.", "error");
    return;
  }
  const series = panel.dataset.series ?? "";
  control.disabled = true;
  protectedStatus(panel, `Updating ${application.displayName}…`, "working");
  try {
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/creator-applications/${encodeURIComponent(application.creatorID)}/review`, {
      method: "POST",
      headers: await protectedHeaders(true, commandKey(control), application.seriesVersion),
      body: JSON.stringify({ expectedVersion: application.seriesVersion, state: target, reason, reviewerNotes }),
    });
    if (!response.ok) throw new Error(await errorMessage(response, "The review transition could not be completed."));
    delete control.dataset.commandKey;
    await reload();
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : "The review transition failed.", "error");
    control.disabled = false;
  }
}

async function commitmentCommand(panel: HTMLElement, application: ReviewerApplication, action: "invite", control: HTMLButtonElement, reload: () => Promise<void>, termsVersion = ""): Promise<void> {
  const series = panel.dataset.series ?? "";
  control.disabled = true;
  protectedStatus(panel, `${stateLabel(action)} in progress for ${application.displayName}…`, "working");
  try {
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/creator-applications/${encodeURIComponent(application.creatorID)}/commitments/${encodeURIComponent(application.commitment.editionSlug)}/${action}`, {
      method: "POST",
      headers: await protectedHeaders(true, commandKey(control), application.seriesVersion),
      body: JSON.stringify({ expectedVersion: application.seriesVersion, ...(termsVersion ? { termsVersion } : {}) }),
    });
    if (!response.ok) throw new Error(await errorMessage(response, `The ${action} action could not be completed.`));
    delete control.dataset.commandKey;
    await reload();
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : `The ${action} action failed.`, "error");
    control.disabled = false;
  }
}

async function loadReviewerQueue(panel: HTMLElement, cursor = "", append = false): Promise<void> {
  const series = panel.dataset.series ?? "";
  const edition = (panel.querySelector<HTMLInputElement>("[data-reviewer-edition]")?.value ?? panel.dataset.edition ?? "").trim();
  if (!validSlug(series) || !validSlug(edition)) {
    protectedStatus(panel, "Choose a valid edition before loading applications.", "error");
    return;
  }
  const content = panel.querySelector<HTMLElement>("[data-protected-content]");
  const list = panel.querySelector<HTMLElement>("[data-reviewer-list]");
  const signIn = panel.querySelector<HTMLButtonElement>("[data-protected-sign-in]");
  const next = panel.querySelector<HTMLButtonElement>("[data-reviewer-next]");
  if (!content || !list || !next) return;
  if (signIn) signIn.disabled = true;
  next.disabled = true;
  protectedStatus(panel, "Loading the protected reviewer queue…", "working");
  try {
    const query = new URLSearchParams({ limit: "25", edition });
    if (cursor) query.set("cursor", cursor);
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/creator-applications?${query}`, { headers: await protectedHeaders() });
    if (!response.ok) throw new Error(await errorMessage(response, response.status === 403 ? "This account does not have reviewer authority." : "The reviewer queue is temporarily unavailable."));
    const page = reviewerQueue(await response.json());
    if (!page) throw new Error("The reviewer queue response was incomplete.");
    if (!append) list.replaceChildren();
    const reload = () => loadReviewerQueue(panel);
    for (const application of page.applications) list.appendChild(reviewerCard(panel, application, reload));
    if (!list.childElementCount) list.appendChild(textElement("p", "No applications match this queue.", "empty"));
    next.hidden = !page.nextCursor;
    next.dataset.cursor = page.nextCursor ?? "";
    next.disabled = false;
    content.hidden = false;
    if (signIn) signIn.hidden = true;
    protectedStatus(panel, `${page.applications.length} application${page.applications.length === 1 ? "" : "s"} loaded.`, "success");
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : "The reviewer queue is temporarily unavailable.", "error");
    if (signIn) signIn.disabled = false;
    next.disabled = false;
  }
}

function applyReviewerFilter(panel: HTMLElement): void {
  const filter = (panel.querySelector("[data-reviewer-filter]") as HTMLSelectElement | null)?.value ?? "";
  for (const card of panel.querySelectorAll<HTMLElement>("[data-state]")) card.hidden = Boolean(filter && card.dataset.state !== filter);
}

async function executeOrganiserOperation(panel: HTMLElement, option: OrganiserOperationOption, control: HTMLButtonElement): Promise<void> {
  const series = panel.dataset.series ?? "";
  const edition = panel.dataset.edition ?? "";
  const version = Number(panel.dataset.competitionVersion ?? "");
  if (!validSlug(series) || !validSlug(edition) || !Number.isSafeInteger(version) || version < 1) return;
  control.disabled = true;
  protectedStatus(panel, `${option.label}…`, "working");
  try {
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/editions/${encodeURIComponent(edition)}/organiser-operations/${encodeURIComponent(option.action)}`, {
      method: "POST",
      headers: await protectedHeaders(true, commandKey(control), version),
      body: JSON.stringify({ expectedVersion: version, selectionHandle: option.selectionHandle }),
    });
    if (!response.ok) throw new Error(await errorMessage(response, "This operation could not be completed."));
    delete control.dataset.commandKey;
    await loadOrganiserOperations(panel);
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : "This operation could not be completed.", "error");
    control.disabled = false;
  }
}

async function loadOrganiserOperations(panel: HTMLElement): Promise<void> {
  const series = panel.dataset.series ?? "";
  const edition = panel.dataset.edition ?? "";
  if (!validSlug(series) || !validSlug(edition)) {
    protectedStatus(panel, "This operations route is invalid.", "error");
    return;
  }
  const content = panel.querySelector<HTMLElement>("[data-protected-content]");
  const signIn = panel.querySelector<HTMLButtonElement>("[data-protected-sign-in]");
  if (!content) return;
  if (signIn) signIn.disabled = true;
  protectedStatus(panel, "Loading the protected operation choices…", "working");
  try {
    const response = await fetch(`/api/v1/series/${encodeURIComponent(series)}/editions/${encodeURIComponent(edition)}/organiser-operations`, { headers: await protectedHeaders() });
    if (!response.ok) throw new Error(await errorMessage(response, response.status === 503 ? "Tournament operations are not configured for this deployment." : "This account does not have organiser authority."));
    const workspace = organiserOperationsWorkspace(await response.json());
    if (!workspace) throw new Error("The organiser operations response was incomplete.");
    panel.dataset.competitionVersion = String(workspace.competitionVersion);
    content.replaceChildren();
    if (!workspace.options.length) content.appendChild(textElement("p", "No tournament operation is currently available.", "empty"));
    for (const option of workspace.options) {
      const card = textElement("article", "", "card");
      card.appendChild(textElement("h3", option.label));
      const button = textElement("button", option.label, "button");
      button.type = "button";
      button.addEventListener("click", () => void executeOrganiserOperation(panel, option, button));
      card.appendChild(button);
      content.appendChild(card);
    }
    content.hidden = false;
    if (signIn) signIn.hidden = true;
    protectedStatus(panel, `${workspace.options.length} operation${workspace.options.length === 1 ? "" : "s"} available.`, "success");
  } catch (error) {
    protectedStatus(panel, error instanceof Error ? error.message : "Tournament operations are unavailable.", "error");
    if (signIn) signIn.disabled = false;
  }
}

if (typeof document !== "undefined") {
  window.competiosAuthBoundary = {
    requireHeaders: angularAuthHeaders,
    requireSubject: angularAuthSubject,
  };
  for (const form of document.querySelectorAll<HTMLFormElement>("[data-creator-application]")) {
    restoreDraft(form);
    form.addEventListener("input", () => saveDraft(form));
    form.addEventListener("change", () => saveDraft(form));
    form.addEventListener("submit", (event) => {
      event.preventDefault();
      if (!form.reportValidity()) return;
      void submit(form);
    });
  }

  for (const panel of document.querySelectorAll<HTMLElement>("[data-creator-application-status]")) {
    panel.querySelector<HTMLButtonElement>("[data-protected-sign-in]")?.addEventListener("click", () => void loadCreatorApplication(panel));
  }

  for (const panel of document.querySelectorAll<HTMLElement>("[data-reviewer-queue]")) {
    panel.querySelector<HTMLButtonElement>("[data-protected-sign-in]")?.addEventListener("click", () => void loadReviewerQueue(panel));
    (panel.querySelector("[data-reviewer-filter]") as HTMLSelectElement | null)?.addEventListener("change", () => applyReviewerFilter(panel));
    panel.querySelector<HTMLButtonElement>("[data-reviewer-next]")?.addEventListener("click", (event) => {
      const button = event.currentTarget as HTMLButtonElement;
      const cursor = button.dataset.cursor ?? "";
      if (cursor) void loadReviewerQueue(panel, cursor, true);
    });
  }

  for (const panel of document.querySelectorAll<HTMLElement>("[data-organiser-operations]")) {
    panel.querySelector<HTMLButtonElement>("[data-protected-sign-in]")?.addEventListener("click", () => void loadOrganiserOperations(panel));
  }
}
