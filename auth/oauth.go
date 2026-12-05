package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
)

const stateTTL = 10 * time.Minute

var httpClient = &http.Client{Timeout: 15 * time.Second}

// PostForm is the OAuth form POST on the shared 15s client, asking for a JSON
// answer: GitHub answers form-encoded without the Accept header.
func PostForm(ctx context.Context, endpoint string, data url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(data.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return httpClient.Do(req)
}

func ConsumePKCE(w http.ResponseWriter, r *http.Request, secure bool) string {
	c, err := r.Cookie("oauth_pkce")
	if err != nil || c.Value == "" {
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name: "oauth_pkce", Value: "", Path: "/",
		MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
	})
	return c.Value
}

func exchangeCode(ctx context.Context, provider, endpoint string, form url.Values, verifier string) (string, error) {
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}
	resp, err := PostForm(ctx, endpoint, form)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return "", fmt.Errorf("%s token: status %d: decode: %w", provider, resp.StatusCode, err)
	}
	if resp.StatusCode != 200 || tok.Error != "" || tok.AccessToken == "" {
		return "", fmt.Errorf("%s token: status %d error %q", provider, resp.StatusCode, tok.Error)
	}
	return tok.AccessToken, nil
}

func getUser(ctx context.Context, provider, endpoint, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s user: %s", provider, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func ExchangeGoogle(ctx context.Context, cfg *core.Config, code, verifier string) (string, error) {
	return exchangeCode(ctx, "google", "https://oauth2.googleapis.com/token", url.Values{
		"code":          {code},
		"client_id":     {cfg.GoogleClientID},
		"client_secret": {cfg.GoogleSecret},
		"redirect_uri":  {AuthBaseURL(cfg) + "/auth/google/callback"},
		"grant_type":    {"authorization_code"},
	}, verifier)
}

func FetchGoogleUser(ctx context.Context, token string) (sub, name, email string, verified bool, err error) {
	var u struct {
		Sub           string `json:"sub"`
		Name          string `json:"name"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := getUser(ctx, "google", "https://www.googleapis.com/oauth2/v3/userinfo", token, &u); err != nil {
		return "", "", "", false, err
	}
	if u.Sub == "" {
		return "", "", "", false, fmt.Errorf("google userinfo: empty sub")
	}
	return u.Sub, u.Name, u.Email, u.EmailVerified, nil
}

func MatchEmailAllowlist(email, allowlist string) bool {
	for pat := range strings.SplitSeq(allowlist, ",") {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if matched, _ := filepath.Match(pat, email); matched {
			return true
		}
	}
	return false
}

func CheckGitHubOrgMember(ctx context.Context, token, org, username string) bool {
	u := fmt.Sprintf("https://api.github.com/orgs/%s/members/%s",
		url.PathEscape(org), url.PathEscape(username))
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := httpClient.Do(req)
	if err != nil {
		slog.Warn("github org check failed", "org", org, "err", err)
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode == http.StatusNoContent
}

type StateIntent struct {
	Intent   string `json:"i,omitempty"`
	LinkFrom string `json:"f,omitempty"`
	Return   string `json:"r,omitempty"`
}

func SignState(secret []byte, p StateIntent) string {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonceB := make([]byte, 16)
	_, _ = rand.Read(nonceB)
	nonce := base64.RawURLEncoding.EncodeToString(nonceB)
	signed := ts + "." + nonce
	if p.Intent != "" || p.LinkFrom != "" || p.Return != "" {
		raw, _ := json.Marshal(p)
		signed += "." + base64.RawURLEncoding.EncodeToString(raw)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signed))
	sig := hex.EncodeToString(mac.Sum(nil))
	return signed + "." + sig
}

func VerifyState(secret []byte, r *http.Request) (StateIntent, bool) {
	var empty StateIntent
	cookie, err := r.Cookie("oauth_state")
	if err != nil {
		return empty, false
	}
	state := r.URL.Query().Get("state")
	if state == "" || state != cookie.Value {
		return empty, false
	}
	parts := strings.Split(state, ".")
	var ts, signed, sig, payload string
	switch len(parts) {
	case 2:
		ts, sig = parts[0], parts[1]
		signed = ts
	case 3:
		ts, sig = parts[0], parts[2]
		signed = ts + "." + parts[1]
	case 4:
		ts, sig = parts[0], parts[3]
		payload = parts[2]
		signed = ts + "." + parts[1] + "." + payload
	default:
		return empty, false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signed))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return empty, false
	}
	tsInt, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return empty, false
	}
	age := time.Since(time.Unix(tsInt, 0))
	if age < 0 || age >= stateTTL {
		return empty, false
	}
	if payload != "" {
		raw, err := base64.RawURLEncoding.DecodeString(payload)
		if err != nil {
			return empty, false
		}
		var p StateIntent
		if err := json.Unmarshal(raw, &p); err != nil {
			return empty, false
		}
		return p, true
	}
	return empty, true
}

func AuthBaseURL(cfg *core.Config) string {
	return strings.TrimRight(cfg.AuthBaseURL, "/")
}

func ExchangeGitHub(ctx context.Context, cfg *core.Config, code, verifier string) (string, error) {
	return exchangeCode(ctx, "github", "https://github.com/login/oauth/access_token", url.Values{
		"client_id":     {cfg.GitHubClientID},
		"client_secret": {cfg.GitHubSecret},
		"code":          {code},
	}, verifier)
}

func FetchGitHubUser(ctx context.Context, token string) (string, string, error) {
	var u struct {
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := getUser(ctx, "github", "https://api.github.com/user", token, &u); err != nil {
		return "", "", err
	}
	if u.Login == "" {
		return "", "", fmt.Errorf("github user: empty login")
	}
	name := u.Name
	if name == "" {
		name = u.Login
	}
	return u.Login, name, nil
}

func ExchangeDiscord(ctx context.Context, cfg *core.Config, code, verifier string) (string, error) {
	return exchangeCode(ctx, "discord", "https://discord.com/api/oauth2/token", url.Values{
		"client_id":     {cfg.DiscordClientID},
		"client_secret": {cfg.DiscordSecret},
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {AuthBaseURL(cfg) + "/auth/discord/callback"},
	}, verifier)
}

func FetchDiscordUser(ctx context.Context, token string) (string, string, error) {
	var u struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Global   string `json:"global_name"`
	}
	if err := getUser(ctx, "discord", "https://discord.com/api/users/@me", token, &u); err != nil {
		return "", "", err
	}
	if u.ID == "" {
		return "", "", fmt.Errorf("discord user: empty id")
	}
	name := u.Global
	if name == "" {
		name = u.Username
	}
	return u.ID, name, nil
}

// NewLinkIntent builds a link-intent state payload for ?intent=link flows.
func NewLinkIntent(linkFrom, returnTo string) StateIntent {
	return StateIntent{Intent: "link", LinkFrom: linkFrom, Return: returnTo}
}

// WritePKCE generates a PKCE verifier, stores it in an HttpOnly cookie, and
// returns the S256 code_challenge to append to the authorize URL.
func WritePKCE(w http.ResponseWriter, secure bool) (challenge string, err error) {
	vb := make([]byte, 32)
	if _, err := rand.Read(vb); err != nil {
		return "", err
	}
	verifier := base64.RawURLEncoding.EncodeToString(vb)
	http.SetCookie(w, &http.Cookie{
		Name: "oauth_pkce", Value: verifier, Path: "/",
		MaxAge: int(stateTTL.Seconds()), HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteLaxMode,
	})
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// WriteStateCookie persists the signed CSRF state in an HttpOnly cookie (the
// redirect side; VerifyState reads it back at callback).
func WriteStateCookie(w http.ResponseWriter, state string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name: "oauth_state", Value: state, Path: "/",
		MaxAge: int(stateTTL.Seconds()), HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}
