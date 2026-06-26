package graph

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/cgrossde/teamscli/internal/idcache"
)

// RefKind identifies the type of a Microsoft Graph / Teams resource reference.
type RefKind int

const (
	RefChat RefKind = iota
	RefChatMessage
	RefChannel
	RefChannelMessage
	RefChannelReply
	RefEvent
	RefMeeting
	RefTranscript
	RefUser
	RefTeam // standalone team reference (team:<teamId>, no channel segment)
	RefMail // a single email message: mail:<8hex> or mail:<nativeId>
	RefMailThread   // a full email conversation: thread:<8hex>
	RefBlob         // a downloaded inline image or attachment: blob:<8hex>
	RefSharePoint   // a SharePoint/OneDrive file URL: https://*.sharepoint.com/...
)

// Ref is a parsed, typed resource reference.
type Ref struct {
	Kind         RefKind
	ChatID       string
	MessageID    string
	TeamID       string
	ChannelID    string
	ReplyID      string
	EventID      string
	MeetingID    string
	TranscriptID string
	UserID       string
	MailID       string // native Exchange item ID for RefMail
	ThreadID     string // native conversationId for RefMailThread
	BlobID       string // 8-hex blob ID for RefBlob
	URL          string // full URL for RefSharePoint
}

// ParseRef parses a <ref> string into a typed Ref.
// Accepted forms:
//
//	chat:<id>                                       (native or 8-hex short)
//	chat:<id>:<msgId>
//	team:<tId>                                      (native or 8-hex short — standalone team)
//	team:<tId>/channel:<cId>                        (native or 8-hex short each)
//	team:<tId>/channel:<cId>:<msgId>
//	team:<tId>/channel:<cId>:<msgId>:<replyId>
//	channel:<cId>                                   (8-hex short only; expands via cache)
//	event:<id>                                      (native or 8-hex short)
//	meeting:<id>                                    (native or 8-hex short)
//	transcript:<meetingId>:<transcriptId>
//	user:<upn-or-short>                             (UPN/email or 8-hex short)
//	mail:<id>                                       (native Exchange item ID or 8-hex short)
//	thread:<id>                                     (native conversationId or 8-hex short)
//	https://teams.microsoft.com/l/...               (Teams deeplink)
//	https://outlook.office.com/mail/inbox/id/...    (Outlook Web deeplink)
//
// When cache is nil, short-ID resolution is skipped (returns the short string
// unchanged, which will fail at the Graph API call site with a clear error).
func ParseRef(s string, cache *idcache.Cache) (Ref, error) {
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		return parseDeeplink(s)
	}

	switch {
	case strings.HasPrefix(s, "chat:"):
		rest := s[len("chat:"):]
		if rest == "" {
			return Ref{}, fmt.Errorf("invalid chat ref %q: missing chat ID; use: chat:<id>", s)
		}
		// Determine whether a message ID is appended: split on the last colon
		// when the trailing token is all decimal digits.
		var msgID string
		if i := strings.LastIndex(rest, ":"); i >= 0 && isAllDigits(rest[i+1:]) {
			msgID = rest[i+1:]
			rest = rest[:i] // rest is now just the chat ID (possibly a short ID)
		}
		// Expand short chat ID regardless of whether a message ID was appended.
		if idcache.IsShortID(rest) {
			native, err := resolveShort(cache, rest, idcache.KindChat)
			if err != nil {
				return Ref{}, fmt.Errorf("chat:%s — %w; run: teamscli chats list to populate the ID cache", rest, err)
			}
			rest = native
		}
		if msgID != "" {
			return Ref{Kind: RefChatMessage, ChatID: rest, MessageID: msgID}, nil
		}
		return Ref{Kind: RefChat, ChatID: rest}, nil

	case strings.HasPrefix(s, "channel:"):
		rest := s[len("channel:"):]
		if rest == "" {
			return Ref{}, fmt.Errorf("invalid channel ref %q: missing channel ID", s)
		}
		// Split off a trailing :<msgId>[:<replyId>] before resolving the channel ID.
		// Message and reply IDs are pure decimal strings.
		var msgID, replyID string
		if i := strings.LastIndex(rest, ":"); i >= 0 && isAllDigits(rest[i+1:]) {
			head, tail := rest[:i], rest[i+1:]
			if j := strings.LastIndex(head, ":"); j >= 0 && isAllDigits(head[j+1:]) {
				replyID = tail
				msgID = head[j+1:]
				rest = head[:j]
			} else {
				msgID = tail
				rest = head
			}
		}
		// rest is now the channel ID alone (short or native).
		var teamID, channelID string
		if idcache.IsShortID(rest) {
			e, err := resolveEntry(cache, rest, idcache.KindChannel)
			if err != nil {
				return Ref{}, fmt.Errorf("channel:%s — %w; run: teamscli channels list --team <id> to populate the ID cache", rest, err)
			}
			teamID, channelID = e.UPN, e.NativeID
		} else {
			// Native channel ID: attempt cache reverse-lookup for the team ID.
			channelID = rest
			if cache != nil {
				if e, err := cache.ResolveNative(rest, idcache.KindChannel); err == nil {
					teamID = e.UPN
				}
			}
			if teamID == "" {
				return Ref{}, fmt.Errorf("channel:%s — team ID not in cache; run: teamscli channels list --team <teamId> to populate the ID cache", rest)
			}
		}
		if replyID != "" {
			return Ref{Kind: RefChannelReply, TeamID: teamID, ChannelID: channelID, MessageID: msgID, ReplyID: replyID}, nil
		}
		if msgID != "" {
			return Ref{Kind: RefChannelMessage, TeamID: teamID, ChannelID: channelID, MessageID: msgID}, nil
		}
		return Ref{Kind: RefChannel, TeamID: teamID, ChannelID: channelID}, nil

	case strings.HasPrefix(s, "team:"):
		// Resolve team ID (which may be a short ID) before splitting on /channel:
		idx := strings.Index(s, "/channel:")
		var teamRaw string
		var channelSuffix string
		if idx < 0 {
			// Standalone team ref: team:<teamId>
			teamRaw = s[len("team:"):]
			if teamRaw == "" {
				return Ref{}, fmt.Errorf("invalid team ref %q: missing team ID", s)
			}
			if idcache.IsShortID(teamRaw) {
				native, err := resolveShort(cache, teamRaw, idcache.KindTeam)
				if err != nil {
					return Ref{}, fmt.Errorf("team:%s — %w; run: teamscli teams list to populate the ID cache", teamRaw, err)
				}
				teamRaw = native
			}
			return Ref{Kind: RefTeam, TeamID: teamRaw}, nil
		}

		teamRaw = s[len("team:"):idx]
		channelSuffix = s[idx+len("/channel:"):]

		if teamRaw == "" {
			return Ref{}, fmt.Errorf("invalid team ref %q: missing team ID", s)
		}
		if idcache.IsShortID(teamRaw) {
			native, err := resolveShort(cache, teamRaw, idcache.KindTeam)
			if err != nil {
				return Ref{}, fmt.Errorf("team:%s — %w; run: teamscli teams list to populate the ID cache", teamRaw, err)
			}
			teamRaw = native
		}

		// channelSuffix: <channelId>[:<msgId>[:<replyId>]]
		// The channelId itself may be a short ID; split off the leading segment.
		segments := strings.SplitN(channelSuffix, ":", 3)
		channelID := segments[0]
		if channelID == "" {
			return Ref{}, fmt.Errorf("invalid team ref %q: missing channel ID", s)
		}
		if idcache.IsShortID(channelID) {
			native, err := resolveShort(cache, channelID, idcache.KindChannel)
			if err != nil {
				return Ref{}, fmt.Errorf("channel:%s — %w; run: teamscli channels list --team <id> to populate the ID cache", channelID, err)
			}
			channelID = native
		}

		switch len(segments) {
		case 1:
			return Ref{Kind: RefChannel, TeamID: teamRaw, ChannelID: channelID}, nil
		case 2:
			return Ref{Kind: RefChannelMessage, TeamID: teamRaw, ChannelID: channelID, MessageID: segments[1]}, nil
		default: // 3
			return Ref{Kind: RefChannelReply, TeamID: teamRaw, ChannelID: channelID, MessageID: segments[1], ReplyID: segments[2]}, nil
		}

	case strings.HasPrefix(s, "event:"):
		id := s[len("event:"):]
		if id == "" {
			return Ref{}, fmt.Errorf("invalid event ref %q: missing event ID; use: event:<id>", s)
		}
		if idcache.IsShortID(id) {
			native, err := resolveShort(cache, id, idcache.KindMeeting)
			if err != nil {
				return Ref{}, fmt.Errorf("event:%s — %w; run: teamscli calendar list to populate the ID cache", id, err)
			}
			id = native
		}
		return Ref{Kind: RefEvent, EventID: id}, nil

	case strings.HasPrefix(s, "meeting:"):
		id := s[len("meeting:"):]
		if id == "" {
			return Ref{}, fmt.Errorf("invalid meeting ref %q: missing meeting ID; use: meeting:<id>", s)
		}
		if idcache.IsShortID(id) {
			native, err := resolveShort(cache, id, idcache.KindMeeting)
			if err != nil {
				return Ref{}, fmt.Errorf("meeting:%s — %w; run: teamscli meetings list to populate the ID cache", id, err)
			}
			id = native
		}
		return Ref{Kind: RefMeeting, MeetingID: id}, nil

	case strings.HasPrefix(s, "transcript:"):
		rest := s[len("transcript:"):]
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return Ref{}, fmt.Errorf("invalid transcript ref %q: use: transcript:<meetingId>:<transcriptId>", s)
		}
		return Ref{Kind: RefTranscript, MeetingID: parts[0], TranscriptID: parts[1]}, nil

	case strings.HasPrefix(s, "user:"):
		upn := s[len("user:"):]
		if upn == "" {
			return Ref{}, fmt.Errorf("invalid user ref %q: missing user ID; use: user:<upn>", s)
		}
		if idcache.IsShortID(upn) {
			e, err := resolveEntry(cache, upn, idcache.KindUser)
			if err != nil {
				return Ref{}, fmt.Errorf("user:%s — %w; run: teamscli people <name> to populate the ID cache", upn, err)
			}
			// Prefer UPN for Graph API calls; fall back to native GUID.
			if e.UPN != "" {
				upn = e.UPN
			} else {
				upn = e.NativeID
			}
		}
		return Ref{Kind: RefUser, UserID: upn}, nil

	case strings.HasPrefix(s, "mail:"):
		id := s[len("mail:"):]
		if id == "" {
			return Ref{}, fmt.Errorf("invalid mail ref %q: missing message ID; use: mail:<id>", s)
		}
		if idcache.IsShortID(id) {
			native, err := resolveShort(cache, id, idcache.KindMail)
			if err != nil {
				return Ref{}, fmt.Errorf("mail:%s — %w; run: teamscli mail list to populate the ID cache", id, err)
			}
			id = native
		}
		return Ref{Kind: RefMail, MailID: id}, nil

	case strings.HasPrefix(s, "thread:"):
		id := s[len("thread:"):]
		if id == "" {
			return Ref{}, fmt.Errorf("invalid thread ref %q: missing conversation ID; use: thread:<id>", s)
		}
		if idcache.IsShortID(id) {
			native, err := resolveShort(cache, id, idcache.KindThread)
			if err != nil {
				return Ref{}, fmt.Errorf("thread:%s — %w; run: teamscli mail list to populate the ID cache", id, err)
			}
			id = native
		}
		return Ref{Kind: RefMailThread, ThreadID: id}, nil

	case strings.HasPrefix(s, "blob:"):
		id := s[len("blob:"):]
		if id == "" {
			return Ref{}, fmt.Errorf("invalid blob ref %q: missing blob ID; use: blob:<8hex>", s)
		}
		if !idcache.IsShortID(id) {
			return Ref{}, fmt.Errorf("invalid blob ref %q: blob ID must be 8 lowercase hex chars", s)
		}
		return Ref{Kind: RefBlob, BlobID: id}, nil

	default:
		return Ref{}, fmt.Errorf("unrecognised ref %q: expected chat:, channel:, team:, event:, meeting:, transcript:, user:, mail:, thread:, blob:, or https://teams.microsoft.com/l/…", s)
	}
}

// parseDeeplink handles https://teams.microsoft.com/l/... URLs and
// https://*.sharepoint.com/... file URLs.
func parseDeeplink(raw string) (Ref, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Ref{}, fmt.Errorf("invalid deeplink URL %q: %w", raw, err)
	}

	if u.Scheme == "https" && strings.HasSuffix(strings.ToLower(u.Host), ".sharepoint.com") {
		return Ref{Kind: RefSharePoint, URL: raw}, nil
	}

	p := u.Path
	q := u.Query()

	switch {
	case strings.HasPrefix(p, "/l/message/"):
		// /l/message/<channelId>/<msgId>
		rest := p[len("/l/message/"):]
		parts := strings.SplitN(rest, "/", 2)
		channelID := parts[0]
		var msgID string
		if len(parts) == 2 {
			msgID = strings.SplitN(parts[1], "/", 2)[0]
		}
		teamID := q.Get("groupId")
		if msgID == "" {
			return Ref{Kind: RefChannel, TeamID: teamID, ChannelID: channelID}, nil
		}
		return Ref{Kind: RefChannelMessage, TeamID: teamID, ChannelID: channelID, MessageID: msgID}, nil

	case strings.HasPrefix(p, "/l/channel/"):
		rest := p[len("/l/channel/"):]
		channelID := strings.SplitN(rest, "/", 2)[0]
		teamID := q.Get("groupId")
		return Ref{Kind: RefChannel, TeamID: teamID, ChannelID: channelID}, nil

	case strings.HasPrefix(p, "/l/chat/"):
		rest := p[len("/l/chat/"):]
		chatID := strings.SplitN(rest, "/", 2)[0]
		return Ref{Kind: RefChat, ChatID: chatID}, nil

	case strings.HasPrefix(p, "/l/meetup-join/"):
		// The meeting ID is the full URL (opaque join link).
		return Ref{Kind: RefMeeting, MeetingID: raw}, nil

	case strings.HasPrefix(p, "/mail/inbox/id/"):
		// Outlook Web deeplink: https://outlook.office.com/mail/inbox/id/<urlencoded>
		encoded := strings.TrimPrefix(p, "/mail/inbox/id/")
		if encoded == "" {
			return Ref{}, fmt.Errorf("invalid Outlook deeplink %q: missing message ID", raw)
		}
		msgID, err := url.QueryUnescape(encoded)
		if err != nil {
			msgID = encoded // use raw if unescape fails
		}
		return Ref{Kind: RefMail, MailID: msgID}, nil

	default:
		return Ref{}, fmt.Errorf("unrecognised Teams deeplink path %q; supported: /l/message/, /l/channel/, /l/chat/, /l/meetup-join/", p)
	}
}

// String returns the canonical string representation of r.
func (r Ref) String() string {
	switch r.Kind {
	case RefChat:
		return "chat:" + r.ChatID
	case RefChatMessage:
		return "chat:" + r.ChatID + ":" + r.MessageID
	case RefTeam:
		return "team:" + r.TeamID
	case RefChannel:
		return "team:" + r.TeamID + "/channel:" + r.ChannelID
	case RefChannelMessage:
		return "team:" + r.TeamID + "/channel:" + r.ChannelID + ":" + r.MessageID
	case RefChannelReply:
		return "team:" + r.TeamID + "/channel:" + r.ChannelID + ":" + r.MessageID + ":" + r.ReplyID
	case RefEvent:
		return "event:" + r.EventID
	case RefMeeting:
		return "meeting:" + r.MeetingID
	case RefTranscript:
		return "transcript:" + r.MeetingID + ":" + r.TranscriptID
	case RefUser:
		return "user:" + r.UserID
	case RefMail:
		return "mail:" + r.MailID
	case RefMailThread:
		return "thread:" + r.ThreadID
	case RefBlob:
		return "blob:" + r.BlobID
	case RefSharePoint:
		return r.URL
	default:
		return fmt.Sprintf("<unknown ref kind %d>", int(r.Kind))
	}
}

// resolveShort resolves a short ID via cache and returns the native ID string.
func resolveShort(cache *idcache.Cache, shortID string, kind idcache.Kind) (string, error) {
	if cache == nil {
		return "", idcache.ErrNotFound
	}
	e, err := cache.Resolve(shortID, kind)
	if err != nil {
		return "", err
	}
	return e.NativeID, nil
}

// resolveEntry resolves a short ID via cache and returns the full Entry.
func resolveEntry(cache *idcache.Cache, shortID string, kind idcache.Kind) (idcache.Entry, error) {
	if cache == nil {
		return idcache.Entry{}, idcache.ErrNotFound
	}
	return cache.Resolve(shortID, kind)
}

// isAllDigits reports whether s is non-empty and contains only ASCII digits.
// Used to distinguish message IDs (pure decimal) from chat ID suffixes.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
