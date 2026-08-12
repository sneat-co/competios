import { describe, expect, it } from "vitest";
import { creatorCommitmentAction, decodeCreatorApplication, decodeReviewerApplication, selectedCommitment } from "../src/client";

describe("creator programme wire contract", () => {
  it("accepts the bounded selected-edition applicant response and selects only that commitment", () => {
    const application = decodeCreatorApplication({
      creatorID: "creator-1",
      state: "approved",
      seriesVersion: 7,
      submittedEditionSlug: "season-1",
      commitment: { editionSlug: "season-2", state: "accepted", termsVersion: "season-2-v1" },
      profile: { displayName: "A Creator", primary: { platform: "youtube", url: "https://youtube.example/a" } },
      listingConsent: true,
      metricsConsent: false,
      publiclyHidden: false,
    });

    expect(application).toBeDefined();
    expect(selectedCommitment(application!)).toEqual({ editionSlug: "season-2", state: "accepted", termsVersion: "season-2-v1" });
    expect(creatorCommitmentAction(application!.commitment.state)).toBe("confirm");
  });

  it("requires the exact reviewer DTO including submitted edition, primary channel, and selected commitment", () => {
    expect(decodeReviewerApplication({
      creatorID: "creator-1",
      state: "approved",
      seriesVersion: 7,
      submittedEditionSlug: "season-1",
      commitment: { editionSlug: "season-2", state: "none" },
      displayName: "A Creator",
      primary: { platform: "YouTube", url: "https://youtube.example/a" },
      reviewerNotes: "Private note",
      declineReason: "Earlier decline",
    })).toMatchObject({ submittedEditionSlug: "season-1", commitment: { editionSlug: "season-2", state: "none" }, primary: { platform: "YouTube" } });

    expect(decodeReviewerApplication({
      creatorID: "creator-1", state: "approved", seriesVersion: 7, submittedEditionSlug: "season-1", commitment: { editionSlug: "season-1", state: "none" }, displayName: "A Creator",
    })).toBeUndefined();
  });

  it("keeps acceptance and confirmation creator-only actions", () => {
    expect(creatorCommitmentAction("invited")).toBe("accept");
    expect(creatorCommitmentAction("accepted")).toBe("confirm");
    expect(creatorCommitmentAction("none")).toBeUndefined();
  });

  it("requires an invited application to carry the exact origin-neutral terms target", () => {
    expect(decodeCreatorApplication({
      creatorID: "creator-1", state: "approved", seriesVersion: 7, submittedEditionSlug: "season-1",
      commitment: { editionSlug: "season-2", state: "invited", termsVersion: "season-2-v1", termsDocumentTarget: { kind: "edition-participation-requirements", seriesSlug: "community-cup", editionSlug: "season-2", documentVersion: "season-2-v1" } },
      profile: { displayName: "A Creator", primary: { platform: "youtube", url: "https://youtube.example/a" } }, listingConsent: true, metricsConsent: false, publiclyHidden: false,
    })?.commitment.termsDocumentTarget).toEqual({ kind: "edition-participation-requirements", seriesSlug: "community-cup", editionSlug: "season-2", documentVersion: "season-2-v1" });
    expect(decodeCreatorApplication({
      creatorID: "creator-1", state: "approved", seriesVersion: 7, submittedEditionSlug: "season-1",
      commitment: { editionSlug: "season-2", state: "invited", termsVersion: "season-2-v1" },
      profile: { displayName: "A Creator", primary: { platform: "youtube", url: "https://youtube.example/a" } }, listingConsent: true, metricsConsent: false, publiclyHidden: false,
    })).toBeUndefined();
  });

  it("fails closed if a private reviewer field reaches the applicant endpoint", () => {
    expect(decodeCreatorApplication({
      creatorID: "creator-1", state: "approved", seriesVersion: 7, submittedEditionSlug: "season-1",
      commitment: { editionSlug: "season-1", state: "none" }, profile: { displayName: "A Creator", primary: { platform: "youtube", url: "https://youtube.example/a" } }, listingConsent: true, metricsConsent: false, publiclyHidden: false, reviewerNotes: "must never be here",
    })).toBeUndefined();
  });

  it("requires the editable public-profile and consent fields while rejecting application private data", () => {
    const base = {
      creatorID: "creator-1", state: "approved", seriesVersion: 7, submittedEditionSlug: "season-1",
      commitment: { editionSlug: "season-1", state: "none" }, profile: { displayName: "A Creator", primary: { platform: "youtube", url: "https://youtube.example/a" } }, listingConsent: true, metricsConsent: false, publiclyHidden: false,
    };
    expect(decodeCreatorApplication(base)).toMatchObject({ profile: { displayName: "A Creator", primary: { platform: "youtube" } }, listingConsent: true, metricsConsent: false });
    expect(decodeCreatorApplication({ ...base, contact: "must-not-reach-self-service@example.test" })).toBeUndefined();
    expect(decodeCreatorApplication({ ...base, publiclyHidden: "false" })).toBeUndefined();
  });

  it("preserves allowed optional applicant and reviewer fields while rejecting malformed optional values", () => {
    const creator = decodeCreatorApplication({
      creatorID: "creator-1", state: "approved", seriesVersion: 7, submittedEditionSlug: "season-1",
      commitment: { editionSlug: "season-1", state: "none", termsVersion: "season-1-v1" },
      profile: { displayName: "A Creator", coarseRegion: "Ireland", category: "Strategy", primary: { platform: "youtube", url: "https://youtube.example/a" } },
      listingConsent: true, metricsConsent: false, publiclyHidden: false,
    });
    expect(creator).toMatchObject({ profile: { coarseRegion: "Ireland", category: "Strategy" } });

    const reviewer = decodeReviewerApplication({
      creatorID: "creator-1", state: "approved", seriesVersion: 7, submittedEditionSlug: "season-1",
      commitment: { editionSlug: "season-1", state: "none" }, displayName: "A Creator", primary: { platform: "YouTube", url: "https://youtube.example/a" },
      coarseRegion: "Ireland", category: "Strategy", contact: "creator@example.test", motivation: "Play", qualifierPlan: "Weekly", listingConsent: true, metricsConsent: false, publiclyHidden: true, reviewerNotes: "Private", declineReason: "Not selected",
    });
    expect(reviewer).toMatchObject({ contact: "creator@example.test", publiclyHidden: true, reviewerNotes: "Private" });
    expect(decodeReviewerApplication({ ...reviewer, seriesVersion: 0 })).toBeUndefined();
    expect(decodeReviewerApplication({ ...reviewer, listingConsent: "true" })).toBeUndefined();
  });
});
