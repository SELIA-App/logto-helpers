// Package logto is a tiny client for the Logto Management API, used by hooks
// to read and update users. It authenticates as an M2M application using the
// OAuth 2.0 client_credentials grant and caches the access token until shortly
// before expiry.
//
// Only the operations this service needs are implemented: fetching,
// searching and patching users. Add more as needed.
package logto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Client is a Management API client. It is safe for concurrent use.
type Client struct {
	Endpoint     string // e.g. "https://sso.example.com"
	Resource     string // e.g. "https://sso.example.com/api"
	ClientID     string
	ClientSecret string
	HTTP         *http.Client

	mu          sync.Mutex
	accessToken string
	exp         time.Time
}

func New(endpoint, resource, clientID, clientSecret string) *Client {
	return &Client{
		Endpoint:     strings.TrimRight(endpoint, "/"),
		Resource:     resource,
		ClientID:     clientID,
		ClientSecret: clientSecret,
		HTTP:         &http.Client{Timeout: 15 * time.Second},
	}
}

// User is the subset of the Logto user object that hooks care about.
type User struct {
	ID           string         `json:"id"`
	Username     *string        `json:"username"`
	PrimaryEmail *string        `json:"primaryEmail"`
	PrimaryPhone *string        `json:"primaryPhone"`
	Name         *string        `json:"name"`
	Profile      Profile        `json:"profile"`
	CustomData   map[string]any `json:"customData"`
}

// Profile mirrors Logto's UserProfile (OIDC standard claims). All fields
// optional; only the name components are used by the identity-sync hook.
type Profile struct {
	FamilyName string `json:"familyName,omitempty"`
	GivenName  string `json:"givenName,omitempty"`
	MiddleName string `json:"middleName,omitempty"`
	Nickname   string `json:"nickname,omitempty"`
	Profile    string `json:"profile,omitempty"`
	Website    string `json:"website,omitempty"`
	Gender     string `json:"gender,omitempty"`
	Birthdate  string `json:"birthdate,omitempty"`
	Zoneinfo   string `json:"zoneinfo,omitempty"`
	Locale     string `json:"locale,omitempty"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	TokenType   string `json:"token_type"`
}

// token returns a valid access token, refreshing it via client_credentials
// when the cached one is missing or close to expiry.
func (c *Client) token() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Refresh 60s before expiry to avoid edge races.
	if c.accessToken != "" && time.Now().Add(60*time.Second).Before(c.exp) {
		return c.accessToken, nil
	}

	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"resource":      {c.Resource},
		"scope":         {"all"},
	}
	req, err := http.NewRequest(http.MethodPost, c.Endpoint+"/oidc/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, string(body))
	}

	var tr tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", fmt.Errorf("decode token response: %w", err)
	}
	if tr.AccessToken == "" {
		return "", errors.New("token response missing access_token")
	}

	c.accessToken = tr.AccessToken
	c.exp = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	return c.accessToken, nil
}

// GetUser fetches a user by ID.
func (c *Client) GetUser(id string) (*User, error) {
	tok, err := c.token()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, c.Endpoint+"/api/users/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("get user %q returned %d: %s", id, resp.StatusCode, string(body))
	}

	var u User
	if err := json.NewDecoder(resp.Body).Decode(&u); err != nil {
		return nil, fmt.Errorf("decode user: %w", err)
	}
	return &u, nil
}

// PatchUser updates the given top-level user fields (e.g. "name",
// "username") in a single PATCH request. Fields absent from the map are
// left untouched.
func (c *Client) PatchUser(id string, fields map[string]any) error {
	tok, err := c.token()
	if err != nil {
		return err
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPatch, c.Endpoint+"/api/users/"+url.PathEscape(id), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("patch user: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("patch user %q returned %d: %s", id, resp.StatusCode, string(respBody))
	}
	return nil
}

// SearchUsers returns the users whose field (e.g. "primaryEmail",
// "primaryPhone") exactly matches value, case-insensitively.
func (c *Client) SearchUsers(field, value string) ([]User, error) {
	tok, err := c.token()
	if err != nil {
		return nil, err
	}
	q := url.Values{
		"search." + field: {value},
		"mode." + field:   {"exact"},
		"isCaseSensitive": {"false"},
	}
	req, err := http.NewRequest(http.MethodGet, c.Endpoint+"/api/users?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("search users by %s returned %d: %s", field, resp.StatusCode, string(body))
	}

	var users []User
	if err := json.NewDecoder(resp.Body).Decode(&users); err != nil {
		return nil, fmt.Errorf("decode users: %w", err)
	}
	return users, nil
}
