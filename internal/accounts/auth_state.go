package accounts

import "slices"

// authState is the status string the connection endpoints report. Remote MCP
// entries and aggregator broker rows (SnapTrade, Plaid) share this vocabulary
// and the transitions in authTransitions.
type authState string

const (
	stateDisconnected          authState = "disconnected"
	stateConnecting            authState = "connecting"             // MCP: server-side handshake or code exchange in flight
	stateAuthorizationRequired authState = "authorization_required" // MCP: the user must authorize at the provider
	stateAwaitingConnection    authState = "awaiting_connection"    // aggregator: the user is at the provider's authorization UI
	stateConnected             authState = "connected"
	stateToolsUnverified       authState = "tools_unverified" // MCP: authorized, but no pinned read tool was offered
	stateReconnectRequired     authState = "reconnect_required"
	stateUnavailable           authState = "unavailable" // Plaid: the broker is not offered for investments
	stateError                 authState = "error"

	// Display-only: derived from configuration, never stored.
	stateUnconfigured authState = "unconfigured"
	stateUnsupported  authState = "unsupported"
)

type authEvent string

const (
	eventBegin              authEvent = "begin"               // MCP start opens a fresh handshake
	eventCallback           authEvent = "callback"            // MCP callback carries a code to exchange
	eventNeedsAuthorization authEvent = "needs_authorization" // MCP provider challenged, or the stored token expired
	eventVerified           authEvent = "verified"            // read access proven with the provider
	eventUnreviewed         authEvent = "unreviewed"          // MCP authorized without any pinned read tool
	eventAwaitUser          authEvent = "await_user"          // aggregator sent the user to link the broker
	eventNeedsReconnect     authEvent = "needs_reconnect"     // a disabled broker link or an expired stored grant
	eventNoInstitution      authEvent = "no_institution"      // Plaid does not offer the broker
	eventFailed             authEvent = "failed"              // an aggregator call failed
	eventDisconnect         authEvent = "disconnect"          // the user declined, or the stored credential was removed
	eventAbandoned          authEvent = "abandoned"           // an attempt ended without a result and no older link exists
	eventRestored           authEvent = "restored"            // an attempt ended without a result; the older link still stands
)

type authRule struct {
	from []authState // nil: allowed from every state
	to   authState
}

// authTransitions is every status change the flows make. Guards sit only
// where the flows have always refused a change: a live MCP connection is not
// restarted, and an abandoned attempt settles only a row still awaiting it.
// Everywhere else the newest provider evidence wins over the previous state.
var authTransitions = map[authEvent]authRule{
	eventBegin:              {from: []authState{stateDisconnected, stateConnecting, stateAuthorizationRequired}, to: stateConnecting},
	eventCallback:           {to: stateConnecting},
	eventNeedsAuthorization: {to: stateAuthorizationRequired},
	eventVerified:           {to: stateConnected},
	eventUnreviewed:         {to: stateToolsUnverified},
	eventAwaitUser:          {to: stateAwaitingConnection},
	eventNeedsReconnect:     {to: stateReconnectRequired},
	eventNoInstitution:      {to: stateUnavailable},
	eventFailed:             {to: stateError},
	eventDisconnect:         {to: stateDisconnected},
	eventAbandoned:          {from: []authState{stateAwaitingConnection}, to: stateDisconnected},
	eventRestored:           {from: []authState{stateAwaitingConnection}, to: stateConnected},
}

// advance returns the state after ev, or from unchanged and false when the
// transition is refused.
func advance(from authState, ev authEvent) (authState, bool) {
	rule, ok := authTransitions[ev]
	if !ok || rule.from != nil && !slices.Contains(rule.from, from) {
		return from, false
	}
	return rule.to, true
}

// stateAfter is advance for unguarded events, whose transition always applies.
func stateAfter(from authState, ev authEvent) authState {
	to, _ := advance(from, ev)
	return to
}
