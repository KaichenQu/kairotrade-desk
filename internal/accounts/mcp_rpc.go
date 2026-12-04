package accounts

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"kairotrade/internal/core"
)

const (
	mcpToolPages   = 5
	mcpToolNameMax = 256
	mcpDiscoverMax = 256
)

var (
	errMCPToolNotPinned = errors.New("MCP tool is not a pinned read tool for this provider")
	errMCPNotConnected  = errors.New("MCP connection is not authorised")
)

// mcpRPC posts one JSON-RPC message to the pinned endpoint. id 0 is a
// notification and returns no result.
func (s *Service) mcpRPC(ctx context.Context, e *mcpEntry, method string, params any, id int) (map[string]any, string, error) {
	e.mu.Lock()
	token := core.String(e.tokens["access_token"])
	session, protocol := e.transportSession, e.protocol
	e.mu.Unlock()
	payload := map[string]any{"jsonrpc": "2.0", "method": method}
	if id > 0 {
		payload["id"] = id
	}
	if params != nil {
		payload["params"] = params
	}
	b, _ := json.Marshal(payload)
	h := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	if session != "" {
		h["Mcp-Session-Id"] = session
	}
	if protocol != "" {
		h["MCP-Protocol-Version"] = protocol
	}
	res, err := s.mcpHTTP(ctx, e, "POST", mcpProviders[e.broker].endpoint, h, strings.NewReader(string(b)))
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode == 401 {
		return nil, res.Header.Get("WWW-Authenticate"), errMCPUnauthorized
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, "", fmt.Errorf("MCP HTTP %d", res.StatusCode)
	}
	if sid := res.Header.Get("Mcp-Session-Id"); sid != "" {
		e.mu.Lock()
		e.transportSession = sid
		e.mu.Unlock()
	}
	if id == 0 {
		return nil, "", nil
	}
	var out map[string]any
	if strings.Contains(res.Header.Get("Content-Type"), "text/event-stream") {
		if out, err = sseResponse(res.Body, id); err != nil {
			return nil, "", err
		}
	} else if err = decodeLimited(res.Body, &out); err != nil {
		return nil, "", err
	}
	if int(core.Number(out["id"])) != id || out["error"] != nil {
		return nil, "", errors.New("invalid MCP response")
	}
	return core.Object(out["result"]), "", nil
}

// sseResponse returns the first event whose JSON-RPC id matches.
func sseResponse(body io.Reader, id int) (map[string]any, error) {
	scanner := bufio.NewScanner(io.LimitReader(body, upstreamBodyLimit))
	scanner.Buffer(make([]byte, 4096), upstreamBodyLimit)
	data := []string{}
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
		if line == "" && len(data) > 0 {
			candidate := map[string]any{}
			if json.Unmarshal([]byte(strings.Join(data, "\n")), &candidate) == nil && int(core.Number(candidate["id"])) == id {
				return candidate, nil
			}
			data = nil
		}
	}
	if scanner.Err() != nil {
		return nil, scanner.Err()
	}
	return nil, errors.New("missing MCP response")
}

// verifyMCP initializes the session and lists tools. Only names in the
// provider's pinned read list become callable, whatever the server annotates.
func (s *Service) verifyMCP(ctx context.Context, e *mcpEntry) error {
	result, challenge, err := s.mcpRPC(ctx, e, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "kairotrade-research", "version": "1.0.0"}}, 1)
	if errors.Is(err, errMCPUnauthorized) {
		if err = s.discoverMCP(ctx, e, challenge); err != nil {
			return err
		}
		return errMCPUnauthorized
	}
	if err != nil {
		return err
	}
	version := core.String(result["protocolVersion"])
	if version == "" {
		return errors.New("invalid MCP initialize")
	}
	e.mu.Lock()
	e.protocol = version
	e.mu.Unlock()
	if _, _, err = s.mcpRPC(ctx, e, "notifications/initialized", nil, 0); err != nil {
		return err
	}
	pinned := mcpProviders[e.broker].reads
	tools := []string{}
	discovered := []string{}
	observed := map[string]bool{}
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < mcpToolPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		out, _, err := s.mcpRPC(ctx, e, "tools/list", params, page+2)
		if err != nil {
			return err
		}
		rows, ok := out["tools"].([]any)
		if !ok {
			return errors.New("invalid tool list")
		}
		for _, x := range rows {
			name := core.String(core.Object(x)["name"])
			if name == "" || len(name) > mcpToolNameMax {
				continue
			}
			if !observed[name] && len(discovered) < mcpDiscoverMax {
				discovered = append(discovered, name)
				observed[name] = true
			}
			if pinned[name] && !seen[name] {
				tools = append(tools, name)
				seen[name] = true
			}
		}
		cursor = core.String(out["nextCursor"])
		if cursor == "" {
			break
		}
		if page == mcpToolPages-1 {
			return errors.New("tool pagination limit")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.active || core.String(e.tokens["access_token"]) == "" {
		return errors.New("authorized read tools required")
	}
	e.tools = tools
	e.discoveredTools = discovered
	e.checked = iso(s.now())
	e.tokenSaved = s.now()
	verdict := eventVerified
	if len(tools) == 0 {
		verdict = eventUnreviewed
	}
	e.status = stateAfter(e.status, verdict)
	return nil
}

// callMCPTool runs one tool through an MCP connection the owner has already
// authorised. No route uses it yet; it is the single place a future reader of
// positions or balances must go through, so the pinned read list is enforced
// here before any request leaves the server.
func (s *Service) callMCPTool(ctx context.Context, owner, broker, tool string, arguments map[string]any) (map[string]any, error) {
	if !mcpProviders[broker].reads[tool] {
		return nil, errMCPToolNotPinned
	}
	s.mu.Lock()
	e := s.mcp[owner+":"+broker]
	status := mcpStatusOf(s.mcpPublicLocked(core.English, owner, broker))
	s.mu.Unlock()
	if e == nil || status != stateConnected {
		return nil, errMCPNotConnected
	}
	e.mu.Lock()
	offered := slices.Contains(e.tools, tool)
	e.mu.Unlock()
	if !offered {
		return nil, errMCPToolNotPinned
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	ctx, cancel := context.WithTimeout(ctx, mcpHandshakeTimeout)
	defer cancel()
	result, _, err := s.mcpRPC(ctx, e, "tools/call", map[string]any{"name": tool, "arguments": arguments}, 1)
	return result, err
}
