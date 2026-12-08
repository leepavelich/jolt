package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TokenSource supplies OAuth access tokens. Refresh is called after a 401
// with the token that was rejected so concurrent callers refresh only once.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	Refresh(ctx context.Context, rejected string) (string, error)
}

// Client is a Jira Cloud REST client for one site (cloud ID).
type Client struct {
	CloudID    string
	Site       string
	BaseURL    string
	HTTP       *http.Client
	Tokens     TokenSource
	MaxRetries int
	Sleep      func(ctx context.Context, d time.Duration) error

	mu       sync.Mutex
	fields   *fieldIDs
	statuses map[string]statusInfo
	statusAt time.Time
}

// NewClient builds a client for https://api.atlassian.com/ex/jira/{cloudID}.
func NewClient(cloudID, siteURL string, tokens TokenSource) *Client {
	return &Client{
		CloudID:    cloudID,
		Site:       strings.TrimRight(siteURL, "/"),
		BaseURL:    "https://api.atlassian.com/ex/jira/" + url.PathEscape(cloudID),
		HTTP:       &http.Client{Timeout: 30 * time.Second},
		Tokens:     tokens,
		MaxRetries: 4,
	}
}

func (c *Client) SiteURL() string { return c.Site }

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func retryable(method, path string) bool {
	return method != http.MethodPost || strings.HasSuffix(path, "/search/jql")
}

// do performs a Jira API call, retrying 429s (honoring Retry-After) and
// transient 502/503/504s with exponential backoff, and refreshing the token
// once on 401.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	token, err := c.Tokens.Token(ctx)
	if err != nil {
		return err
	}
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	refreshed := false
	for attempt := 0; ; attempt++ {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if retryable(method, path) && attempt < c.MaxRetries {
				if err := c.sleep(ctx, backoff(attempt)); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("Jira %s %s: %w", method, path, err)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if readErr != nil {
			return readErr
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized && isScopeMismatch(data):
			// Atlassian returns HTTP 401 ("Unauthorized; scope does not match") when
			// an OAuth token lacks a granular scope. Refreshing won't fix it and
			// mapping it to ErrReauth hides which endpoint failed.
			return parseAPIError(http.StatusForbidden, method, path, data)
		case resp.StatusCode == http.StatusUnauthorized && !refreshed:
			refreshed = true
			attempt--
			if token, err = c.Tokens.Refresh(ctx, token); err != nil {
				return err
			}
			continue
		case resp.StatusCode == http.StatusUnauthorized:
			return ErrReauth
		case (resp.StatusCode == http.StatusTooManyRequests ||
			(retryable(method, path) && (resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504))) &&
			attempt < c.MaxRetries:
			wait := backoff(attempt)
			if ra := retryAfter(resp.Header.Get("Retry-After")); ra > 0 {
				wait = ra
			}
			if err := c.sleep(ctx, wait); err != nil {
				return err
			}
			continue
		case resp.StatusCode >= 300:
			return parseAPIError(resp.StatusCode, method, path, data)
		}
		if out != nil && len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("decoding Jira %s %s: %w", method, path, err)
			}
		}
		return nil
	}
}

func backoff(attempt int) time.Duration {
	d := 500 * time.Millisecond << attempt
	if d > 8*time.Second {
		d = 8 * time.Second
	}
	return d + time.Duration(rand.Int64N(int64(250*time.Millisecond)))
}

func retryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	var d time.Duration
	if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
		d = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(v); err == nil {
		d = time.Until(t)
	}
	if d < 0 {
		return 0
	}
	return min(d, 30*time.Second)
}

func isScopeMismatch(body []byte) bool {
	return strings.Contains(strings.ToLower(string(body)), "scope")
}

func parseAPIError(status int, method, path string, body []byte) error {
	e := &APIError{Status: status, Method: method, Path: path}
	var payload struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
		Message       string            `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil {
		e.Messages = append(e.Messages, payload.ErrorMessages...)
		keys := make([]string, 0, len(payload.Errors))
		for k := range payload.Errors {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			e.Messages = append(e.Messages, payload.Errors[k])
		}
		if payload.Message != "" {
			e.Messages = append(e.Messages, payload.Message)
		}
	}
	return e
}

// paginate walks an Agile endpoint using startAt/maxResults.
func paginate[T any](ctx context.Context, c *Client, path string, q url.Values, pick func(page *agilePage[T]) []T) ([]T, error) {
	var out []T
	start := 0
	for {
		qq := url.Values{}
		for k, v := range q {
			qq[k] = v
		}
		qq.Set("startAt", strconv.Itoa(start))
		if qq.Get("maxResults") == "" {
			qq.Set("maxResults", "50")
		}
		var page agilePage[T]
		if err := c.do(ctx, http.MethodGet, path, qq, nil, &page); err != nil {
			return nil, err
		}
		items := pick(&page)
		out = append(out, items...)
		start += len(items)
		if len(items) == 0 || page.IsLast || (page.Total > 0 && start >= page.Total) || (page.Total == 0 && !page.hasIsLast()) {
			return out, nil
		}
	}
}

type agilePage[T any] struct {
	StartAt    int  `json:"startAt"`
	MaxResults int  `json:"maxResults"`
	Total      int  `json:"total"`
	IsLast     bool `json:"isLast"`
	Values     []T  `json:"values"`
	Issues     []T  `json:"issues"`
	rawIsLast  *bool
}

func (p *agilePage[T]) UnmarshalJSON(b []byte) error {
	type plain agilePage[T]
	var aux struct {
		plain
		IsLast *bool `json:"isLast"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	*p = agilePage[T](aux.plain)
	p.rawIsLast = aux.IsLast
	if aux.IsLast != nil {
		p.IsLast = *aux.IsLast
	}
	return nil
}

func (p *agilePage[T]) hasIsLast() bool { return p.rawIsLast != nil }
