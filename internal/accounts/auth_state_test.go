package accounts

import "testing"

func TestAuthStateTransitions(t *testing.T) {
	everyStored := []authState{stateDisconnected, stateConnecting, stateAuthorizationRequired, stateAwaitingConnection, stateConnected, stateToolsUnverified, stateReconnectRequired, stateUnavailable, stateError}
	for _, tc := range []struct {
		name  string
		from  authState
		event authEvent
		want  authState
		ok    bool
	}{
		// Remote MCP.
		{"start from nothing", stateDisconnected, eventBegin, stateConnecting, true},
		{"restart an unfinished handshake", stateConnecting, eventBegin, stateConnecting, true},
		{"restart after expiry or abandoned authorization", stateAuthorizationRequired, eventBegin, stateConnecting, true},
		{"live connection is not restarted", stateConnected, eventBegin, stateConnected, false},
		{"connection under tool review is not restarted", stateToolsUnverified, eventBegin, stateToolsUnverified, false},
		{"provider challenge", stateConnecting, eventNeedsAuthorization, stateAuthorizationRequired, true},
		{"stored token expired", stateConnected, eventNeedsAuthorization, stateAuthorizationRequired, true},
		{"callback exchanges the code", stateAuthorizationRequired, eventCallback, stateConnecting, true},
		{"pinned read tools offered", stateConnecting, eventVerified, stateConnected, true},
		{"no pinned read tool offered", stateConnecting, eventUnreviewed, stateToolsUnverified, true},
		// Aggregators.
		{"send the user to link", stateDisconnected, eventAwaitUser, stateAwaitingConnection, true},
		{"relink a connected broker", stateConnected, eventAwaitUser, stateAwaitingConnection, true},
		{"plaid item verified", stateAwaitingConnection, eventVerified, stateConnected, true},
		{"institution not offered", stateAwaitingConnection, eventNoInstitution, stateUnavailable, true},
		{"provider call failed", stateAwaitingConnection, eventFailed, stateError, true},
		{"user declined", stateAwaitingConnection, eventDisconnect, stateDisconnected, true},
		{"item removed", stateError, eventDisconnect, stateDisconnected, true},
		{"grant expired", stateConnected, eventNeedsReconnect, stateReconnectRequired, true},
		{"abandoned attempt with no older item", stateAwaitingConnection, eventAbandoned, stateDisconnected, true},
		{"abandoned attempt keeps the older item", stateAwaitingConnection, eventRestored, stateConnected, true},
		{"abandon never overrides a result", stateError, eventAbandoned, stateError, false},
		{"abandon never overrides a connection", stateConnected, eventAbandoned, stateConnected, false},
		{"restore never overrides a failure", stateError, eventRestored, stateError, false},
		{"restore never overrides unavailable", stateUnavailable, eventRestored, stateUnavailable, false},
		{"unknown event", stateConnected, authEvent("teleport"), stateConnected, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := advance(tc.from, tc.event)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("advance(%s, %s) = %s, %v; want %s, %v", tc.from, tc.event, got, ok, tc.want, tc.ok)
			}
		})
	}
	known := map[authState]bool{}
	for _, s := range everyStored {
		known[s] = true
	}
	for ev, rule := range authTransitions {
		if !known[rule.to] {
			t.Errorf("%s leads to %q, which is not a stored state", ev, rule.to)
		}
		for _, from := range rule.from {
			if !known[from] {
				t.Errorf("%s guards on %q, which is not a stored state", ev, from)
			}
		}
	}
}
