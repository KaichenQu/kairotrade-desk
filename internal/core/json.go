package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func Decode(r *http.Request, target any) error {
	d := json.NewDecoder(r.Body)
	d.UseNumber()
	if err := d.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return errors.New("invalid JSON body")
	}
	return nil
}

func ReadJSON(r *http.Request) (map[string]any, error) {
	v := map[string]any{}
	err := Decode(r, &v)
	return v, err
}

func SSE(w http.ResponseWriter, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
		return err
	}
	return http.NewResponseController(w).Flush()
}

func Done(w http.ResponseWriter) error {
	if _, err := io.WriteString(w, "data: [DONE]\n\n"); err != nil {
		return err
	}
	return http.NewResponseController(w).Flush()
}

func FetchJSON(ctx context.Context, client *http.Client, method, url string, headers map[string]string, body, target any) (int, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return 0, err
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	res, err := client.Do(r)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("upstream HTTP %d", res.StatusCode)
	}
	if target == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(res.Body, 32<<20))
		return res.StatusCode, err
	}
	d := json.NewDecoder(io.LimitReader(res.Body, 32<<20))
	d.UseNumber()
	err = d.Decode(target)
	return res.StatusCode, err
}
