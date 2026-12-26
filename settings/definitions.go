package settings

import (
	"context"
	"errors"
	"math"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const MaxValueBytes = 8192

var (
	ErrUnknown     = errors.New("unknown service or setting")
	ErrInvalid     = errors.New("invalid setting value")
	ErrUnavailable = errors.New("platform validation unavailable, retry the write")
	ErrConflict    = errors.New("settings changed, retry the write")
)

type Definition struct {
	Daemon  string
	Key     string
	Secret  bool
	Help    string
	Default string
	check   func(context.Context, string) error
	env     func(string) (string, bool)
}

var definitions = []Definition{
	{"teled", "TELEGRAM_BOT_TOKEN", true, "Telegram bot token, from @BotFather", "", checkTelegram, nil},
	{"discd", "DISCORD_TOKEN", true, "Discord bot token, from the Developer Portal. Write Bot and a space before it.", "", checkDiscord, nil},
	{"slakd", "SLACK_BOT_TOKEN", true, "Slack bot token (xoxb-...), from OAuth & Permissions of the Slack app", "", checkSlack, nil},
	{"slakd", "SLACK_SIGNING_SECRET", true, "Slack signing secret, from Basic Information of the Slack app", "", checkToken, nil},
	{"slakd", "SLAKD_USERS_CACHE_TTL", false, "User and channel cache lifetime in seconds", "900", checkSeconds, envCacheSeconds},
	{"emaid", "EMAIL_ACCOUNT", false, "Mailbox address", "", checkAddress, nil},
	{"emaid", "EMAIL_PASSWORD", true, "Mailbox password. Gmail needs an app password.", "", checkText, nil},
	{"emaid", "EMAIL_REFRESH_TOKEN", true, "Mailbox OAuth refresh token", "", checkToken, nil},
	{"emaid", "EMAIL_TRUSTED_AUTHSERV", false, "Trusted authentication service ID", "", checkText, nil},
	{"emaid", "EMAIL_TRUSTED_DOMAINS", false, "Comma-separated trusted sender domains", "", checkText, nil},
	{"emaid", "EMAIL_STRICT_AUTH", false, "Require a trusted authentication result", "false", checkBool, nil},
	{"emaid", "EMAIL_UNVERIFIED_SUBJECT_PREFIX", false, "Mark unverified mail in the subject", "false", checkBool, nil},
	{"routd", "OBSERVE_WINDOW_MESSAGES", false, "Maximum ambient messages in a turn", "10", checkInt, envInt},
	{"routd", "OBSERVE_WINDOW_CHARS", false, "Maximum ambient characters in a turn", "4000", checkInt, envInt},
	{"routd", "ENGAGEMENT_TTL", false, "Conversation engagement window. Use 0 to disable it.", "30m", checkEngagementTTL, envNonnegativeDuration},
	{"routd", "SEND_DISABLED_CHANNELS", false, "Comma-separated channels with delivery disabled", "", checkText, nil},
	{"routd", "SEND_DISABLED_GROUPS", false, "Comma-separated groups with delivery disabled", "", checkText, nil},
	{"routd", "ONBOARDING_PLATFORMS", false, "Comma-separated platforms that allow chat onboarding", "", checkText, nil},
	{"routd", "TTS_ENABLED", false, "Enable voice synthesis", "false", checkTrueFalse, envTrueFalse},
	{"routd", "TTS_VOICE", false, "Default synthesis voice", "af_bella", checkNonemptyText, envNonempty},
	{"routd", "TTS_MODEL", false, "Voice synthesis model", "kokoro", checkNonemptyText, envNonempty},
	{"routd", "TTS_TIMEOUT", false, "Voice synthesis request timeout", "15s", checkDuration, envDuration},
	{"onbod", "ONBOARDING_GREETING", false, "Greeting for a new chat", "", checkText, nil},
	{"onbod", "ONBOARD_POLL_INTERVAL", false, "Time between onboarding checks", "10s", checkDuration, envPositiveDuration},
	{"googd", "GDRIVE_POLL_INTERVAL", false, "Time between Drive checks, with a 10s minimum", "30s", checkDriveInterval, envDriveInterval},
}

var serviceName = regexp.MustCompile(`^[a-z][A-Za-z0-9_.-]{0,62}$`)

func ServiceKind(service string) string {
	daemon, label, variant := strings.Cut(service, "-")
	if !serviceName.MatchString(service) || (variant && label == "") {
		return ""
	}
	for _, def := range definitions {
		if def.Daemon == daemon {
			return daemon
		}
	}
	return ""
}

// Definitions returns the declarations for a service, or all declarations when service is empty.
func Definitions(service string) []Definition {
	if service == "" {
		return slices.Clone(definitions)
	}
	var result []Definition
	daemon := ServiceKind(service)
	for _, def := range definitions {
		if def.Daemon == daemon {
			result = append(result, def)
		}
	}
	return result
}

func Lookup(service, key string) (Definition, error) {
	daemon := ServiceKind(service)
	for _, def := range definitions {
		if def.Daemon == daemon && def.Key == key {
			return def, nil
		}
	}
	return Definition{}, ErrUnknown
}

func checkSeconds(_ context.Context, value string) error {
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || seconds <= 0 || seconds > math.MaxInt64/int64(time.Second) {
		return ErrInvalid
	}
	return nil
}

func checkBool(_ context.Context, value string) error {
	switch strings.ToLower(value) {
	case "true", "1", "yes", "on", "false", "0", "no", "off":
		return nil
	}
	return ErrInvalid
}

func checkAddress(_ context.Context, value string) error {
	if value == "" {
		return nil
	}
	addr, err := mail.ParseAddress(value)
	if err != nil || addr.Address != value {
		return ErrInvalid
	}
	return nil
}

func checkText(_ context.Context, value string) error {
	if strings.ContainsFunc(value, unicode.IsControl) {
		return ErrInvalid
	}
	return nil
}

func checkToken(_ context.Context, value string) error {
	for _, char := range value {
		if char <= ' ' || char >= 127 {
			return ErrInvalid
		}
	}
	return nil
}

func envInt(value string) (string, bool) {
	n, err := strconv.Atoi(value)
	return strconv.Itoa(n), err == nil
}

func envCacheSeconds(value string) (string, bool) {
	n, err := strconv.Atoi(value)
	return strconv.Itoa(n), err == nil && time.Duration(n)*time.Second > 0
}

func envNonnegativeDuration(value string) (string, bool) {
	d, err := time.ParseDuration(value)
	return d.String(), err == nil && d >= 0
}

func envDuration(value string) (string, bool) {
	d, err := time.ParseDuration(value)
	return d.String(), err == nil
}

func envPositiveDuration(value string) (string, bool) {
	d, err := time.ParseDuration(value)
	return d.String(), err == nil && d > 0
}

func envDriveInterval(value string) (string, bool) {
	d, err := time.ParseDuration(strings.TrimSpace(value))
	return max(10*time.Second, d).String(), err == nil && d > 0
}

func envTrueFalse(value string) (string, bool) {
	return strconv.FormatBool(value == "true"), value != ""
}

func envNonempty(value string) (string, bool) { return value, value != "" }

func checkInt(_ context.Context, value string) error {
	if n, err := strconv.Atoi(value); err != nil || n < 0 {
		return ErrInvalid
	}
	return nil
}

func checkEngagementTTL(_ context.Context, value string) error {
	if _, ok := envNonnegativeDuration(value); !ok {
		return ErrInvalid
	}
	return nil
}

func checkDriveInterval(_ context.Context, value string) error {
	d, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil || d < 10*time.Second {
		return ErrInvalid
	}
	return nil
}

func checkNonemptyText(ctx context.Context, value string) error {
	if strings.TrimSpace(value) == "" {
		return ErrInvalid
	}
	return checkText(ctx, value)
}

func checkDuration(_ context.Context, value string) error {
	if _, ok := envPositiveDuration(value); !ok {
		return ErrInvalid
	}
	return nil
}

func checkTrueFalse(_ context.Context, value string) error {
	if value != "true" && value != "false" {
		return ErrInvalid
	}
	return nil
}
