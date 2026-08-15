# Competition-management competitor research

**Last verified:** 2026-08-15

This directory tracks the three competitors most useful for deciding how
Competios should package and price its product:

1. [Challonge](challonge/README.md) — the low-cost, broad self-service baseline
   for brackets, communities and developer integrations.
2. [Toornament](toornament/README.md) — the closest direct benchmark because it
   sells separately to organisers and to game studios or publishers.
3. [Tournify](tournify/README.md) — the clearest event-led alternative for
   schools, clubs, associations and recurring sports organisers.

The shortlist is deliberately capped at three. It covers the three commercial
models Competios needs to understand — mass-market subscription, organiser
versus studio packaging, and pay-per-event — without turning the research into
an unranked catalogue.

## Executive summary

| Competitor | Free entry point | Representative organiser prices | Higher-value offer | Main lesson for Competios |
|---|---|---|---|---|
| Challonge | US$0, advertising-supported, up to 256 participants per tournament | Premier: US$12 monthly or US$6.99/month billed annually | Organised Play starts at US$49/month billed annually; developer API plans are separate | A generic bracket is a commodity. Challonge can serve substantial grassroots events very cheaply. |
| Toornament | €0, up to 32 participants per tournament | €19/tournament; €19/month billed annually or €29 monthly for Community; €69/€89 for Circuit; Arena from €229/€299 | Game-studio plans run from €139/€190 to Platform from €2,199/€2,990 per month | Separate organiser and studio products, then charge for outcomes such as branding, circuits, automation, API access, onboarding and control. |
| Tournify | €0 per event, up to 8 teams | €20 online-esports event; €40 event up to 60 teams; €120 event with unlimited teams | €300/year including VAT for up to 30 tournaments; custom quote beyond that | Event passes fit episodic budgets and let buyers pay only when a real competition is ready to run. |

All prices above are the vendors' displayed prices. “Billed annually” is kept as
the vendor describes it; no annual invoice total is inferred unless the vendor
states one. Tournify expressly states that its €300 annual price includes VAT.
Other prices should not be assumed to include tax.

## What the market says

### Free is a deliberately constrained acquisition product

None of these vendors makes its complete professional product permanently free
under a generous cross-event usage allowance. Their free limits are attached to
each tournament or event instead:

- Challonge funds its free tier with advertising, limits each tournament to 256
  participants, and charges a registration-order fee.
- Toornament limits Free to 32 participants per tournament.
- Tournify limits each free tournament to 8 teams.

This was materially different from Competios's former policy of free use up to
1,000 monthly active participants with no expiry. That policy would have made
nearly every club, regional league and ordinary commercial organiser a
permanent free user, even when the competition is sponsored, charges entry
fees or saves its operator meaningful paid labour.

### Buyers pay for professional outcomes, not raw participant volume

The recurring paid gates across the shortlist are:

- custom branding, embeds, domains and dedicated publishing surfaces;
- participant registration and paid-registration tooling;
- more organisers, roles and permissions;
- recurring communities, circuits, leaderboards and reusable structures;
- sponsor presentation, exports and mobile publishing;
- API access, automation and game-account linking;
- onboarding, priority support, data control, SSO and white-label delivery.

Participant capacity is used as a boundary, but it is not the whole value story.
Competios should therefore use capacity as a guardrail and package the outcomes
an organiser or studio is actually buying.

### Organisers and studios are two different businesses

Toornament provides the clearest evidence. Its organiser ladder begins with a
€19 one-event purchase and reaches Arena at €299/month on monthly billing. Its
separate game-studio ladder begins at €190/month on monthly billing, rises to
€690 for custom integration and automation, and reaches €2,990 for a dedicated
white-label platform.

Competios's former single ladder did the reverse: it gave organisers almost
everything for free, then asked a game studio with 62,000 active competitors for
only US$33/month. Our inference is that this disparity was both an economic risk
and a credibility risk: it could signal that integration, production risk and
support are worth less than a small professional organiser's event budget.

## Implications for Competios

1. **Do not compete on being the cheapest bracket.** Challonge already makes
   that category inexpensive and mature. Competios must sell the consequence of
   its integrity model: a disputed result can be corrected without rewriting
   history; retries cannot duplicate a score; concurrent organisers cannot
   silently overwrite each other.
2. **Make free depend on use and buyer type, not only scale.** A bounded free
   Community plan can support personal hobby groups, accredited schools and
   qualifying nonprofits. Commercial, sponsored and paid-entry competitions
   should have a paid path even when they are small.
3. **Let recurring physical events compound.** The founder chose €9/month or
   €99/year for one venue to run unlimited supported events, with up to 100
   participants in each event. This differs deliberately from the per-event
   benchmark: frequency creates product distribution. A one-time event above
   100 participants instead uses a €99–€999 capacity band, so exceptional scale
   still has a commercial boundary without requiring a Venue subscription.
4. **Separate organiser and platform pricing.** Self-service organiser plans can
   be transparent. Studio integration, white label, SSO, data controls, support
   commitments and operational risk belong in sales-assisted annual contracts
   with an implementation fee.
5. **Price the product that exists.** Until Competios has automated onboarding
   and billing, the Venue subscription is a manually agreed founding policy,
   not instant self-service. Paid-participation fees—5% for Competios-handled
   payments or €1 per paid participant with connected Stripe—remain policy
   until registration and payment capabilities actually ship. Studio
   capabilities remain a separate sales-assisted product.

## Sources and method

Only current vendor-controlled pricing, product, help and terms pages were used
for price facts. Each dossier links claims to its primary source and notes gaps
or ambiguities instead of filling them with third-party estimates. Prices and
packaging can change; re-verify the source pages before using this research in a
public comparison or a commercial decision.
