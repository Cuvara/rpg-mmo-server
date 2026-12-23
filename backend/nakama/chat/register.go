package chat

import (
	"fmt"
	"strings"

	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Realtime message ids this package registers. They are the Go names of the
// rtapi.Envelope oneof members (Envelope_ChannelJoin and so on), which is how
// Nakama names a message for RegisterBeforeRt and RegisterAfterRt. Nakama
// compares them without regard to case, but the exact name is used here so the
// check below can be strict.
const (
	MsgChannelJoin          = "ChannelJoin"
	MsgChannelMessageSend   = "ChannelMessageSend"
	MsgChannelMessageUpdate = "ChannelMessageUpdate"
)

// Register builds the hooks from d and registers them with initializer:
//
//   - RegisterBeforeRt "ChannelJoin"          -> Hooks.BeforeChannelJoin
//   - RegisterBeforeRt "ChannelMessageSend"   -> Hooks.BeforeChannelMessageSend
//   - RegisterBeforeRt "ChannelMessageUpdate" -> Hooks.BeforeChannelMessageUpdate
//   - RegisterAfterRt  "ChannelMessageSend"   -> Hooks.AfterChannelMessageSend
//   - RegisterBeforeListChannelMessages       -> Hooks.BeforeListChannelMessages
//
// RegisterBeforeRt takes a free string, so a typo would silently register a hook
// that never runs and leave the channel open. Register therefore checks every id
// against the message names of rtapi.Envelope and fails if one is unknown.
func Register(initializer runtime.Initializer, d Deps) error {
	h, err := New(d)
	if err != nil {
		return fmt.Errorf("chat register: %w", err)
	}
	for _, id := range []string{MsgChannelJoin, MsgChannelMessageSend, MsgChannelMessageUpdate} {
		if !knownRtMessage(id) {
			return fmt.Errorf("chat register: %q is not a realtime message name", id)
		}
	}
	if d.Moderation == nil && d.Logger != nil {
		d.Logger.Warn("chat: no ModerationReader injected; mute and ban are not enforced")
		h.warnNoModeration.Do(func() {}) // already said
	}
	if err := initializer.RegisterBeforeRt(MsgChannelJoin, h.BeforeChannelJoin); err != nil {
		return fmt.Errorf("chat register before %s: %w", MsgChannelJoin, err)
	}
	if err := initializer.RegisterBeforeRt(MsgChannelMessageSend, h.BeforeChannelMessageSend); err != nil {
		return fmt.Errorf("chat register before %s: %w", MsgChannelMessageSend, err)
	}
	if err := initializer.RegisterBeforeRt(MsgChannelMessageUpdate, h.BeforeChannelMessageUpdate); err != nil {
		return fmt.Errorf("chat register before %s: %w", MsgChannelMessageUpdate, err)
	}
	if err := initializer.RegisterAfterRt(MsgChannelMessageSend, h.AfterChannelMessageSend); err != nil {
		return fmt.Errorf("chat register after %s: %w", MsgChannelMessageSend, err)
	}
	if err := initializer.RegisterBeforeListChannelMessages(h.BeforeListChannelMessages); err != nil {
		return fmt.Errorf("chat register before list channel messages: %w", err)
	}
	return nil
}

// knownRtMessage reports whether id is the name of a member of the Envelope
// "message" oneof. The names come from the generated descriptor, so they cannot
// drift from nakama-common.
func knownRtMessage(id string) bool {
	oneof := (&rtapi.Envelope{}).ProtoReflect().Descriptor().Oneofs().ByName("message")
	if oneof == nil {
		return false
	}
	fields := oneof.Fields()
	for i := 0; i < fields.Len(); i++ {
		if goCamelCase(fields.Get(i)) == id {
			return true
		}
	}
	return false
}

// goCamelCase turns a proto field name ("channel_message_send") into the Go
// oneof wrapper name ("ChannelMessageSend"): the first letter and each letter
// after an underscore are upper-cased and the underscores dropped.
func goCamelCase(fd protoreflect.FieldDescriptor) string {
	var b strings.Builder
	upper := true
	for _, r := range string(fd.Name()) {
		switch {
		case r == '_':
			upper = true
		case upper:
			b.WriteString(strings.ToUpper(string(r)))
			upper = false
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
