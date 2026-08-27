package competios

import (
	"context"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/competios/contract4competios"
)

// DraftAuthority resolves a host-supplied principal and current Space context
// into the only draft principal the application will pass to a repository. It
// must authenticate the actor and check current Space access itself; caller
// roles, ownership claims and presentation evidence are never inputs here.
//
// Resolve is called for every S0 request, including rejected provisional and
// anonymous callers, before a protected repository operation can occur.
type DraftAuthority interface {
	ResolveDraftPrincipal(context.Context, contract4competios.CallerContext) (DraftPrincipal, error)
}

// ProvisionalDraftAuthority resolves only server-validated provisional
// Telegram ownership and its stable intended-Space/opaque context. It must not
// create an application account or derive authority from raw Telegram IDs.
type ProvisionalDraftAuthority interface {
	ResolveProvisionalDraftPrincipal(context.Context, contract4competios.CallerContext) (DraftOwner, error)
}

// DraftClaimSourceAuthority independently resolves current server-validated
// proof of the provisional source owner from trusted host request context.
// The public claim command deliberately contains no source identity or proof.
type DraftClaimSourceAuthority interface {
	ResolveProvisionalDraftClaimSource(context.Context, contract4competios.DraftID) (DraftOwner, error)
}

// ApprovedDraftRuleset is an immutable ruleset approved for a new Chess
// Raiders draft. The provider may make network calls; the application invokes
// it before entering the repository operation.
type ApprovedDraftRuleset struct {
	Version     string
	DisplayName string
}

// DraftRulesetProvider owns game/ruleset approval outside repository
// transactions. RevalidatePinnedChessRaiders is intentionally separate: final
// submission must check the immutable pin immediately before its atomic
// repository submission, without treating a stale observation as approval.
type DraftRulesetProvider interface {
	ApprovedChessRaiders(context.Context) (ApprovedDraftRuleset, error)
	RevalidatePinnedChessRaiders(context.Context, string) error
}

// DraftClock makes expiry behaviour deterministic in the application layer.
// A nil clock uses time.Now.
type DraftClock func() time.Time
