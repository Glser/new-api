package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// The shared plumbing every detection service speaks over: one bounded HTTP
// round trip and the URL join its endpoints hang off. The wire details of a
// service itself live in its own file, such as
// group_iq_provider_chanshui.go.

// groupIQMaxResponseBody bounds a provider response so a misbehaving service
// cannot make the gateway buffer an unbounded body.
const groupIQMaxResponseBody = 1 << 20

// groupIQProviderURL joins a service address with a path suffix.
func groupIQProviderURL(endpoint, suffix string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if base == "" {
		return "", errors.New("detection provider address is empty")
	}
	return base + suffix, nil
}

// groupIQProviderDo sends one request to the provider. Responses are read
// through a limit, and the body is returned only for successful status codes.
func groupIQProviderDo(ctx context.Context, method, url string, headers map[string]string, body []byte) ([]byte, error) {
	return groupIQProviderDoLimited(ctx, method, url, headers, body, groupIQMaxResponseBody)
}

func groupIQProviderDoLimited(ctx context.Context, method, url string, headers map[string]string, body []byte, limit int64) ([]byte, error) {
	if err := ValidateSSRFProtectedFetchURL(url); err != nil {
		return nil, fmt.Errorf("detection provider address rejected: %w", err)
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := GetSSRFProtectedHTTPClient()
	if client == nil {
		return nil, errors.New("detection provider client is not initialized")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &groupIQProviderStatus{code: resp.StatusCode, body: data}
	}
	if int64(len(data)) > limit {
		return nil, ErrGroupIQProviderInvalid
	}
	return data, nil
}

type groupIQProviderStatus struct {
	code int
	body []byte
}

func (err *groupIQProviderStatus) Error() string {
	return fmt.Sprintf("detection provider returned status %d", err.code)
}
