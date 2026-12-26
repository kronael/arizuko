package settings

import (
	"context"
	"errors"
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
	// env normalizes a value, or refuses it; .env and a save share it. A setting
	// without env takes the text as it is, and check judges a save.
	check func(context.Context, string) error
	env   func(string) (string, bool)
}

var definitions = []Definition{
	{"teled", "TELEGRAM_BOT_TOKEN", true, "Telegram bot token, from @BotFather", "", checkTelegram, nil},
	{"discd", "DISCORD_TOKEN", true, "Discord bot token, from the Developer Portal. Write Bot and a space before it.", "", checkDiscord, nil},
	{"slakd", "SLACK_BOT_TOKEN", true, "Slack bot token (xoxb-...), from OAuth & Permissions of the Slack app", "", checkSlack, nil},
	{"slakd", "SLACK_SIGNING_SECRET", true, "Slack signing secret, from Basic Information of the Slack app", "", checkToken, nil},
	{"slakd", "SLAKD_USERS_CACHE_TTL", false, "User and channel cache lifetime in seconds", "900", nil, envCacheSeconds},
	{"emaid", "EMAIL_ACCOUNT", false, "Mailbox address", "", checkAddress, nil},
	{"emaid", "EMAIL_PASSWORD", true, "Mailbox password. Gmail needs an app password.", "", checkText, nil},
	{"emaid", "EMAIL_REFRESH_TOKEN", true, "Mailbox OAuth refresh token", "", checkToken, nil},
	{"emaid", "EMAIL_TRUSTED_AUTHSERV", false, "Trusted authentication service ID", "", checkText, nil},
	{"emaid", "EMAIL_TRUSTED_DOMAINS", false, "Comma-separated trusted sender domains", "", checkText, nil},
	{"emaid", "EMAIL_STRICT_AUTH", false, "Require a trusted authentication result", "false", checkTrueFalse, nil},
	{"emaid", "EMAIL_UNVERIFIED_SUBJECT_PREFIX", false, "Mark unverified mail in the subject", "false", checkTrueFalse, nil},
	{"routd", "OBSERVE_WINDOW_MESSAGES", false, "Maximum ambient messages in a turn", "10", nil, envInt},
	{"routd", "OBSERVE_WINDOW_CHARS", false, "Maximum ambient characters in a turn", "4000", nil, envInt},
	{"routd", "ENGAGEMENT_TTL", false, "Conversation engagement window. Use 0 to disable it.", "30m", nil, envNonnegativeDuration},
	{"routd", "SEND_DISABLED_CHANNELS", false, "Comma-separated channels with delivery disabled", "", checkText, nil},
	{"routd", "SEND_DISABLED_GROUPS", false, "Comma-separated groups with delivery disabled", "", checkText, nil},
	{"routd", "ONBOARDING_PLATFORMS", false, "Comma-separated platforms that allow chat onboarding", "", checkText, nil},
	{"routd", "TTS_ENABLED", false, "Enable voice synthesis", "false", nil, envTrueFalse},
	{"routd", "TTS_VOICE", false, "Default synthesis voice", "af_bella", nil, envNonempty},
	{"routd", "TTS_MODEL", false, "Voice synthesis model", "kokoro", nil, envNonempty},
	{"routd", "TTS_TIMEOUT", false, "Voice synthesis request timeout", "15s", nil, envPositiveDuration},
	{"onbod", "ONBOARDING_GREETING", false, "Greeting for a new chat", "", checkText, nil},
	{"onbod", "ONBOARD_POLL_INTERVAL", false, "Time between onboarding checks", "10s", nil, envPositiveDuration},
	{"googd", "GDRIVE_POLL_INTERVAL", false, "Time between Drive checks, with a 10s minimum", "30s", nil, envDriveInterval},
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
	return strconv.Itoa(n), err == nil && n >= 0
}

func envCacheSeconds(value string) (string, bool) {
	n, err := strconv.Atoi(value)
	return strconv.Itoa(n), err == nil && time.Duration(n)*time.Second > 0
}

func envNonnegativeDuration(value string) (string, bool) {
	d, err := time.ParseDuration(value)
	return d.String(), err == nil && d >= 0
}

func envPositiveDuration(value string) (string, bool) {
	d, err := time.ParseDuration(value)
	return d.String(), err == nil && d > 0
}

func envDriveInterval(value string) (string, bool) {
	d, err := time.ParseDuration(strings.TrimSpace(value))
	return d.String(), err == nil && d >= 10*time.Second
}

func envTrueFalse(value string) (string, bool) {
	return value, value == "true" || value == "false"
}

func envNonempty(value string) (string, bool) { return value, value != "" }

func checkTrueFalse(_ context.Context, value string) error {
	if value != "true" && value != "false" {
		return ErrInvalid
	}
	return nil
}
