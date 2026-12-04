package accounts

import (
	"regexp"
	"strings"
	"testing"
)

func TestConnectionRegistryIsConsistent(t *testing.T) {
	seen := map[string]bool{}
	order := []string{}
	for _, p := range connectionProviders {
		key := string(p.kind) + ":" + p.id
		if seen[key] {
			t.Fatalf("duplicate provider %s", key)
		}
		seen[key] = true
		switch p.kind {
		case kindAggregator:
			order = append(order, p.id)
			if p.agg == nil || p.agg.ready == nil || p.agg.start == nil || p.agg.revoke == nil || p.name == "" || p.agg.mode == "" {
				t.Errorf("aggregator %s lacks a flow step", p.id)
			}
			if p.flow != flowOAuthPKCE && p.flow != flowLink {
				t.Errorf("aggregator %s has MCP flow %s", p.id, p.flow)
			}
		case kindRemoteMCP:
			if p.agg != nil {
				t.Errorf("MCP %s carries aggregator steps", p.id)
			}
			m := p.mcp
			switch p.flow {
			case flowNone:
				if m.endpoint != "" || len(m.reads) != 0 {
					t.Errorf("%s has no verified endpoint but pins one", p.id)
				}
			case flowMCPPublic:
				if !m.publicData || m.scope != "" {
					t.Errorf("%s public-data flow must not request an account scope", p.id)
				}
			case flowMCPOAuth:
				if m.publicData {
					t.Errorf("%s OAuth flow marked public-data", p.id)
				}
			default:
				t.Errorf("MCP %s has aggregator flow %s", p.id, p.flow)
			}
			if m.endpoint != "" {
				if _, err := officialURL(m.endpoint, p.id); err != nil {
					t.Errorf("%s endpoint is outside its own pinned domains: %v", p.id, err)
				}
			}
		default:
			t.Errorf("unknown kind %q", p.kind)
		}
	}
	if strings.Join(order, ",") != "snaptrade,plaid" {
		t.Fatalf("aggregator order is part of the providers response: %v", order)
	}
	if len(mcpProviders) != len(connectionProviders)-len(order) {
		t.Fatal("derived MCP map lost an entry")
	}
}

// A pinned list is a read allowlist. A name that reads like a write must never
// be added, whatever the provider annotates it with.
func TestPinnedMCPToolsAreReadsOnly(t *testing.T) {
	write := regexp.MustCompile(`(?i)(^|_)(place|cancel|submit|create|modify|replace|transfer|withdraw|confirm|delete|update|input)(_|$)|(place|cancel|submit|create|modify|replace|transfer|withdraw)[A-Z]`)
	for broker, p := range mcpProviders {
		for tool, ok := range p.reads {
			if ok && write.MatchString(tool) {
				t.Errorf("%s pins write-like tool %s", broker, tool)
			}
		}
	}
	if len(mcpProviders["ibkr"].reads) != 0 || len(mcpProviders["binance"].reads) != 0 || len(mcpProviders["alpaca"].reads) != 0 {
		t.Fatal("providers without a verified tool catalog must deny every tool")
	}
}
