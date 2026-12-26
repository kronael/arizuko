package settings

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var telegramToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

var platformClient = http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

// CheckCredential uses the declared platform check for a startup credential.
func CheckCredential(ctx context.Context, service, key, value string) error {
	def, err := Lookup(service, key)
	if err != nil {
		return err
	}
	return def.check(ctx, value)
}

func checkTelegram(ctx context.Context, value string) error {
	if value == "" {
		return nil
	}
	if !telegramToken.MatchString(value) {
		return ErrInvalid
	}
	var result struct {
		OK *bool `json:"ok"`
	}
	if err := decodePlatform(ctx, http.MethodGet, "https://api.telegram.org/bot"+value+"/getMe", "", http.StatusNotFound, &result); err != nil {
		return err
	}
	if result.OK == nil {
		return ErrUnavailable
	}
	if !*result.OK {
		return ErrInvalid
	}
	return nil
}

func checkDiscord(ctx context.Context, value string) error {
	if value == "" {
		return nil
	}
	token, _ := strings.CutPrefix(value, "Bot ")
	if token == "" || checkToken(ctx, token) != nil {
		return ErrInvalid
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := decodePlatform(ctx, http.MethodGet, "https://discord.com/api/v10/users/@me", value, 0, &result); err != nil {
		return err
	}
	if result.ID == "" {
		return ErrUnavailable
	}
	return nil
}

func checkSlack(ctx context.Context, value string) error {
	if value == "" {
		return nil
	}
	if err := checkToken(ctx, value); err != nil {
		return err
	}
	var result struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := decodePlatform(ctx, http.MethodPost, "https://slack.com/api/auth.test", "Bearer "+value, 0, &result); err != nil {
		return err
	}
	if result.OK {
		return nil
	}
	switch result.Error {
	case "invalid_auth", "not_authed", "account_inactive", "token_revoked", "not_allowed_token_type":
		return ErrInvalid
	}
	return ErrUnavailable
}

func decodePlatform(ctx context.Context, method, endpoint, authorization string, rejection int, result any) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return ErrInvalid
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	// Transport errors can contain the Telegram token in the URL.
	resp, err := platformClient.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close() //nolint:errcheck // the response is read-only
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, rejection:
		return ErrInvalid
	case http.StatusOK:
	default:
		return ErrUnavailable
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(result); err != nil {
		return ErrUnavailable
	}
	return nil
}
