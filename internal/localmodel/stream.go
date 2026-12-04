package localmodel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *Service) token(ctx context.Context, owner string) (string, error) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	s.mu.Lock()
	epoch := s.epoch[owner]
	c, err := s.read(owner)
	s.mu.Unlock()
	if err != nil || !hasScope(c.Scope, "chatgpt.tokens.use.direct") {
		return "", errors.New("ChatGPT plan is not connected")
	}
	if time.Until(c.ExpiresAt) > 2*time.Minute {
		return c.AccessToken, nil
	}
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {c.ClientID}, "refresh_token": {c.RefreshToken}, "resource": {resource}}
	var t tokenResponse
	if err := s.postForm(ctx, s.tokenURL, form, &t); err != nil {
		return "", err
	}
	if t.AccessToken == "" || t.RefreshToken == "" || !strings.EqualFold(t.TokenType, "Bearer") || !hasScope(t.Scope, "chatgpt.tokens.use.direct") || t.ExpiresIn <= 0 || t.ExpiresIn > 86400 {
		return "", errors.New("invalid refreshed ChatGPT session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch[owner] != epoch || ctx.Err() != nil {
		return "", errors.New("ChatGPT plan session was disconnected")
	}
	c.AccessToken, c.RefreshToken, c.Scope, c.ExpiresAt = t.AccessToken, t.RefreshToken, t.Scope, time.Now().Add(time.Duration(t.ExpiresIn)*time.Second)
	if err := s.write(owner, c); err != nil {
		return "", err
	}
	return c.AccessToken, nil
}

func (s *Service) Stream(ctx context.Context, owner, instructions string, messages []any, onText func(string) error) error {
	ctx, cancel := context.WithCancel(ctx)
	run := &activeRun{cancel: cancel}
	s.mu.Lock()
	if s.active[owner] == nil {
		s.active[owner] = map[*activeRun]struct{}{}
	}
	s.active[owner][run] = struct{}{}
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.active[owner], run)
		if len(s.active[owner]) == 0 {
			delete(s.active, owner)
		}
		s.mu.Unlock()
	}()
	token, err := s.token(ctx, owner)
	if err != nil {
		return err
	}
	model, err := s.model(ctx, token)
	if err != nil {
		return err
	}
	input := append([]any{}, messages...)
	request := map[string]any{"model": model, "instructions": instructions, "input": input, "store": false, "stream": true}
	b, err := json.Marshal(request)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.responseURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	client := *s.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("ChatGPT plan request returned HTTP %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 16<<20))
	scanner.Buffer(make([]byte, 4096), 2<<20)
	completed := false
	var output strings.Builder
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) != nil {
			continue
		}
		switch event.Type {
		case "response.output_text.delta":
			if event.Delta != "" {
				if output.Len()+len(event.Delta) > 4<<20 {
					return errors.New("ChatGPT plan response is too large")
				}
				output.WriteString(event.Delta)
			}
		case "response.completed":
			completed = true
		case "response.failed", "response.incomplete", "error":
			return errors.New("ChatGPT plan inference did not complete")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if !completed {
		return errors.New("ChatGPT plan stream ended before completion")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return onText(output.String())
}

func (s *Service) model(ctx context.Context, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.modelsURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	var catalog struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if err := s.fetch(req, &catalog); err != nil {
		return "", err
	}
	for _, m := range catalog.Models {
		if m.Visibility == "list" && m.Slug != "" {
			return m.Slug, nil
		}
	}
	return "", errors.New("no ChatGPT plan model available")
}
