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
}

var definitions = []Definition{
	{"teled", "TELEGRAM_BOT_TOKEN", true, "Telegram bot token", "", checkTelegram},
	{"discd", "DISCORD_TOKEN", true, "Discord credential. Prefix a bot token with Bot and a space.", "", checkDiscord},
	{"slakd", "SLACK_BOT_TOKEN", true, "Slack bot token", "", checkSlack},
	{"slakd", "SLACK_SIGNING_SECRET", true, "Slack webhook signing secret", "", checkToken},
	{"slakd", "SLAKD_USERS_CACHE_TTL", false, "User and channel cache lifetime in seconds", "900", checkSeconds},
	{"emaid", "EMAIL_ACCOUNT", false, "Mailbox address", "", checkAddress},
	{"emaid", "EMAIL_PASSWORD", true, "Mailbox password", "", checkText},
	{"emaid", "EMAIL_REFRESH_TOKEN", true, "Mailbox OAuth refresh token", "", checkToken},
	{"emaid", "EMAIL_TRUSTED_AUTHSERV", false, "Trusted authentication service ID", "", checkText},
	{"emaid", "EMAIL_TRUSTED_DOMAINS", false, "Comma-separated trusted sender domains", "", checkText},
	{"emaid", "EMAIL_STRICT_AUTH", false, "Require a trusted authentication result", "false", checkBool},
	{"emaid", "EMAIL_UNVERIFIED_SUBJECT_PREFIX", false, "Mark unverified mail in the subject", "false", checkBool},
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
