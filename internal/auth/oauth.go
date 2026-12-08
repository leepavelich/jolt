// Package auth implements Atlassian OAuth 2.0 (3LO) and Jolt sessions.
package auth

import (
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

	"github.com/leepavelich/jolt/internal/jira"
	"github.com/leepavelich/jolt/internal/model"
)

// Scopes requested from Atlassian, in the order shown on the setup screen.
var Scopes = []string{
	"offline_access",
	"read:me",
	"read:jira-work",
	"write:jira-work",
	"read:jira-user",
	"read:project:jira",
	"read:board-scope:jira-software",
	"write:board-scope:jira-software",
	"read:sprint:jira-software",
	"write:sprint:jira-software",
	"read:issue:jira-software",
	"write:issue:jira-software",
}

type Endpoints struct {
	Authorize string
	Token     string
	Resources string
	JiraAPI   string
	Me        string
}

var AtlassianEndpoints = Endpoints{
	Authorize: "https://auth.atlassian.com/authorize",
	Token:     "https://auth.atlassian.com/oauth/token",
	Resources: "https://api.atlassian.com/oauth/token/accessible-resources",
	JiraAPI:   "https://api.atlassian.com/ex/jira",
	Me:        "https://api.atlassian.com/me",
}

type OAuth struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Endpoints    Endpoints
	HTTP         *http.Client
}

func NewOAuth(clientID, clientSecret, redirectURL string) *OAuth {
	return &OAuth{ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL,
		Endpoints: AtlassianEndpoints, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

type Token struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
}

// AuthorizeURL is the Atlassian consent URL for state.
func (o *OAuth) AuthorizeURL(state string) string {
	q := url.Values{
		"audience":      {"api.atlassian.com"},
		"client_id":     {o.ClientID},
		"scope":         {strings.Join(Scopes, " ")},
		"redirect_uri":  {o.RedirectURL},
		"state":         {state},
		"response_type": {"code"},
		"prompt":        {"consent"},
	}
	return o.Endpoints.Authorize + "?" + q.Encode()
}

func (o *OAuth) Exchange(ctx context.Context, code string) (Token, error) {
	return o.token(ctx, map[string]string{
		"grant_type": "authorization_code", "client_id": o.ClientID, "client_secret": o.ClientSecret,
		"code": code, "redirect_uri": o.RedirectURL,
	}, "")
}

// Refresh exchanges a (single-use, rotating) refresh token for a new token set.
func (o *OAuth) Refresh(ctx context.Context, refreshToken string) (Token, error) {
	if refreshToken == "" {
		return Token{}, jira.ErrReauth
	}
	return o.token(ctx, map[string]string{
		"grant_type": "refresh_token", "client_id": o.ClientID, "client_secret": o.ClientSecret, "refresh_token": refreshToken,
	}, refreshToken)
}

func (o *OAuth) token(ctx context.Context, body map[string]string, oldRefresh string) (Token, error) {
	payload, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.Endpoints.Token, bytes.NewReader(payload))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("atlassian token endpoint: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var tr struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Error        string `json:"error"`
		Description  string `json:"error_description"`
	}
	_ = json.Unmarshal(data, &tr)
	if resp.StatusCode >= 400 || tr.AccessToken == "" {
		if tr.Error == "invalid_grant" || tr.Error == "unauthorized_client" || resp.StatusCode == http.StatusForbidden {
			return Token{}, fmt.Errorf("%w (%s)", jira.ErrReauth, strings.TrimSpace(tr.Error+" "+tr.Description))
		}
		return Token{}, fmt.Errorf("atlassian token endpoint: HTTP %d %s %s", resp.StatusCode, tr.Error, tr.Description)
	}
	if tr.RefreshToken == "" {
		tr.RefreshToken = oldRefresh
	}
	if tr.ExpiresIn <= 0 {
		tr.ExpiresIn = 3600
	}
	return Token{AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken, ExpiresAt: time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)}, nil
}

func (o *OAuth) getJSON(ctx context.Context, u, accessToken string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	return json.Unmarshal(data, out)
}

// AccessibleResources lists the Jira sites the grant covers.
func (o *OAuth) AccessibleResources(ctx context.Context, accessToken string) ([]model.Site, error) {
	var raw []struct {
		ID        string   `json:"id"`
		Name      string   `json:"name"`
		URL       string   `json:"url"`
		AvatarURL string   `json:"avatarUrl"`
		Scopes    []string `json:"scopes"`
	}
	if err := o.getJSON(ctx, o.Endpoints.Resources, accessToken, &raw); err != nil {
		return nil, err
	}
	sites := []model.Site{}
	for _, r := range raw {
		jiraScoped := len(r.Scopes) == 0
		for _, s := range r.Scopes {
			if strings.Contains(s, "jira") {
				jiraScoped = true
			}
		}
		if jiraScoped {
			sites = append(sites, model.Site{ID: r.ID, Name: r.Name, URL: strings.TrimRight(r.URL, "/"), AvatarURL: r.AvatarURL})
		}
	}
	return sites, nil
}

// Me returns the signed-in user via Jira's /myself, falling back to /me.
func (o *OAuth) Me(ctx context.Context, accessToken, cloudID string) (model.User, error) {
	var myself struct {
		AccountID    string            `json:"accountId"`
		DisplayName  string            `json:"displayName"`
		EmailAddress string            `json:"emailAddress"`
		AvatarURLs   map[string]string `json:"avatarUrls"`
	}
	var errMyself error
	if cloudID != "" {
		errMyself = o.getJSON(ctx, o.Endpoints.JiraAPI+"/"+url.PathEscape(cloudID)+"/rest/api/3/myself", accessToken, &myself)
		if errMyself == nil && myself.AccountID != "" {
			return model.User{AccountID: myself.AccountID, DisplayName: myself.DisplayName, Email: myself.EmailAddress, AvatarURL: myself.AvatarURLs["48x48"]}, nil
		}
	}
	var me struct {
		AccountID string `json:"account_id"`
		Name      string `json:"name"`
		Email     string `json:"email"`
		Picture   string `json:"picture"`
	}
	if err := o.getJSON(ctx, o.Endpoints.Me, accessToken, &me); err != nil {
		return model.User{}, errors.Join(errMyself, err)
	}
	return model.User{AccountID: me.AccountID, DisplayName: me.Name, Email: me.Email, AvatarURL: me.Picture}, nil
}
