package schema

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
)

const (
	AttachmentRetryAt = "attachment_retry_at"
	AttachmentState   = "attachment_retry_state"
)

// The attributes an activity item carries: what the feed renders, and nothing
// else.
const (
	AttrActChatJID = "chat_jid"
	AttrActSender  = "sender"
	AttrActSource  = "source"
	AttrActVerb    = "verb"
	AttrActPreview = "preview"
	AttrActBot     = "is_bot_message"
)

// ActivityPartition is the one partition the feed lives in.
const ActivityPartition = OwnerRoutd

// ActivityPreviewChars is the bound the HTTP surface applies, moved to the
// write so the read cannot widen it.
const ActivityPreviewChars = 80

// ActivityKey is the coordinate of one message's feed entry.
func ActivityKey(msgKey objstore.Key) objstore.Key {
	return objstore.Key{Partition: ActivityPartition, Sort: msgKey.Sort}
}

// SortItemsDescending puts items in newest-first key order, for a reader that
// merged two partitions.
func SortItemsDescending(items []objstore.Item) {
	sort.Slice(items, func(i, j int) bool { return items[i].Key.Sort > items[j].Key.Sort })
}

// ParseCount reads a stored counter back.
func ParseCount(v string) (int, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%q is not a count", v)
	}
	return n, nil
}

// The attributes a delivery item carries: the pointer, and the attempt count.
const (
	AttrDelChatJID  = "chat_jid"
	AttrDelAttempts = "attempts"
)

func StatusDeliveryAttrs(m core.Message) map[string]string {
	attrs := map[string]string{AttrDelChatJID: m.ChatJID, "next_attempt_at": core.TS(retry.Next(0, retry.Failure{Kind: "transient"}, m.Timestamp, time.Time{}).NextAt)}
	if m.StatusRevision > 0 {
		attrs["queued_at"] = core.TS(time.Now())
		attrs["next_attempt_at"] = core.TS(retry.Next(0, retry.Failure{Kind: "transient"}, time.Now(), time.Time{}).NextAt)
		attrs["revision"] = strconv.Itoa(m.StatusRevision)
		switch {
		case m.StatusPhase == "cleared":
			attrs["operation"] = "delete"
		case m.PlatformID != "":
			attrs["operation"] = "edit"
		default:
			attrs["operation"] = "send"
		}
	}
	return attrs
}

func DeliveryDueAt(it objstore.Item) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, it.Attrs["next_attempt_at"])
}

// The attributes a folder-feed item carries: the pointer, and what the feed
// filters on before it dereferences one.
const (
	AttrFeedChatJID  = "chat_jid"
	AttrFeedSender   = "sender"
	AttrFeedObserved = "is_observed"
	AttrFeedBot      = "is_bot_message"
)

func FolderFeedKey(folder string, msgKey objstore.Key) (objstore.Key, error) {
	if folder == "" {
		return objstore.Key{}, errors.New("folder feed entry carries no folder, which is " +
			"its partition")
	}
	return objstore.Key{Partition: folder, Sort: msgKey.Sort}, nil
}
