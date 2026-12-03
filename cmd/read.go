package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/cgrossde/teamscli/internal/planea"
	"github.com/spf13/cobra"
)

// NewReadCmd returns the "read" command.
func NewReadCmd() *cobra.Command {
	var profile string
	var asJSON bool
	var pretty bool
	var showBody bool
	var origID bool
	var outPath string

	cmd := &cobra.Command{
		Use:   "read <ref>",
		Short: "Read a Teams resource by ref",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return fmt.Errorf("usage: teamscli read <ref>")
			}

			var err error
			if profile == "" {
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			cache := cacheFor(profile)

			r, err := graph.ParseRef(args[0], cache)
			if err != nil {
				return err
			}

			c, err := graph.NewClient(profile)
			if err != nil {
				return err
			}

			ctx := context.Background()
			w := cmd.OutOrStdout()

			switch r.Kind {
			case graph.RefChat:
				return readChat(ctx, c, w, r, asJSON, cache, origID)
			case graph.RefChatMessage:
				return readChatMessage(ctx, c, w, r, asJSON, pretty, origID, cache, profile)
			case graph.RefChannel:
				return readChannel(w, r, asJSON, origID)
			case graph.RefChannelMessage:
				return readChannelMessage(ctx, c, w, r, asJSON, pretty, origID, profile, cache)
			case graph.RefChannelReply:
				return readChannelReply(ctx, c, w, r, asJSON, pretty, origID, profile, cache)
			case graph.RefEvent:
				return readEvent(ctx, c, w, r, asJSON, showBody, cache, origID)
			case graph.RefTranscript:
				return readTranscriptRef(ctx, c, w, r, asJSON, outPath, profile, cmd.ErrOrStderr())
			case graph.RefUser:
				return readUser(ctx, c, w, r, asJSON, cache, origID, profile)
			case graph.RefMail:
				return readMail(ctx, c, w, r, asJSON, origID, cache)
			case graph.RefMailThread:
				return readMailThread(ctx, c, w, r, asJSON, origID, cache)
			case graph.RefBlob:
				return readBlob(ctx, w, r, asJSON, profile, outPath)
			case graph.RefSharePoint:
				return readSharePoint(ctx, w, r, asJSON, profile, outPath)
			default:
				return fmt.Errorf("unsupported ref kind")
			}
		},
	}

	cmd.Flags().StringVar(&profile, "profile", "", "credential profile to use")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON output")
	cmd.Flags().BoolVar(&pretty, "pretty", false, "use ANSI formatting for message bodies")
	cmd.Flags().BoolVar(&showBody, "show-body", false, "include the event body/description (for event: refs)")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	cmd.Flags().StringVar(&outPath, "out", "", "destination for blob/SharePoint downloads (file path or directory; default: current directory using the original filename)")
	return cmd
}

// ---------------------------------------------------------------------------
// RefChat
// ---------------------------------------------------------------------------

func readChat(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON bool, cache *idcache.Cache, origID bool) error {
	ch, err := graph.GetChat(ctx, c, r.ChatID)
	if err != nil {
		return err
	}

	if cache != nil {
		cache.UpsertSilent(idcache.Entry{
			ShortID:  idcache.ShortID(ch.ID),
			Kind:     idcache.KindChat,
			NativeID: ch.ID,
			Display:  graph.ChatDisplayName(ch),
			LastSeen: time.Now(),
		})
	}

	if asJSON {
		return json.NewEncoder(w).Encode(map[string]any{
			"id":       ch.ID,
			"short_id": idcache.KindedShortID(idcache.KindChat, ch.ID),
			"chatType": ch.ChatType,
			"topic":    ch.Topic,
			"members":  ch.Members,
		})
	}

	fmt.Fprintf(w, "Chat: %s (%s)\n", graph.ChatDisplayName(ch), ch.ChatType)
	if len(ch.Members) > 0 {
		names := make([]string, 0, len(ch.Members))
		for _, m := range ch.Members {
			if m.DisplayName != "" {
				names = append(names, m.DisplayName)
			} else if m.Email != "" {
				names = append(names, m.Email)
			}
		}
		fmt.Fprintf(w, "    Members: %s\n", strings.Join(names, ", "))
	}
	fmt.Fprintf(w, "    → teamscli history chat:%s\n", shortRef(ch.ID, origID))
	return nil
}

// ---------------------------------------------------------------------------
// RefChatMessage
// ---------------------------------------------------------------------------

func readChatMessage(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON, pretty, origID bool, cache *idcache.Cache, profile string) error {
	m, err := graph.GetChatMessage(ctx, c, r.ChatID, r.MessageID)
	if err != nil {
		return err
	}

	blobs, bodyOverride := identifyMessageBlobs(cache, m)
	if bodyOverride != "" {
		m.Body.Content = bodyOverride
	}
	attBlobIDs := buildAttBlobIDs(m, blobs)
	containerRef := "chat:" + shortRef(r.ChatID, origID)

	if asJSON {
		return json.NewEncoder(w).Encode(graph.FormatMessageJSON(m, blobs))
	}

	if pretty && m.Body.ContentType == "html" {
		var b strings.Builder
		ts := m.CreatedDateTime
		if t, err := time.Parse(time.RFC3339, m.CreatedDateTime); err == nil {
			ts = t.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(&b, "%s · %s\n%s\n→ teamscli read %s:%s\n",
			graph.SenderName(m), ts,
			graph.HTMLToANSI(m.Body.Content),
			containerRef, m.ID,
		)
		appendBlobLines(&b, blobs)
		fmt.Fprint(w, b.String())
		return nil
	}

	fmt.Fprint(w, graph.FormatMessageWithAttachmentBlobIDs(m, containerRef, attBlobIDs))
	return nil
}

// ---------------------------------------------------------------------------
// RefChannel
// ---------------------------------------------------------------------------

func readChannel(w io.Writer, r graph.Ref, asJSON bool, origID bool) error {
	if asJSON {
		return json.NewEncoder(w).Encode(map[string]any{
			"id":       r.ChannelID,
			"short_id": idcache.KindedShortID(idcache.KindChannel, r.ChannelID),
		})
	}
	channelRef := idcache.KindedShortID(idcache.KindChannel, r.ChannelID)
	if origID {
		channelRef = r.ChannelID
	}
	fmt.Fprintf(w, "Channel: %s\n", channelRef)
	fmt.Fprintf(w, "→ teamscli history channel:%s\n", shortRef(r.ChannelID, origID))
	return nil
}

// ---------------------------------------------------------------------------
// RefChannelMessage
// ---------------------------------------------------------------------------

func readChannelMessage(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON, pretty, origID bool, profile string, cache *idcache.Cache) error {
	pc := planea.NewClient(profile)
	root, replies, err := planea.GetChannelMessage(ctx, pc, profile, r.TeamID, r.ChannelID, r.MessageID)
	if err != nil {
		return err
	}

	containerRef := "channel:" + shortRef(r.ChannelID, origID)

	if asJSON {
		rootBlobs, rootOverride := identifyMessageBlobs(cache, root)
		if rootOverride != "" {
			root.Body.Content = rootOverride
		}
		if err := json.NewEncoder(w).Encode(graph.FormatMessageJSON(root, rootBlobs)); err != nil {
			return err
		}
		for _, rep := range replies {
			repBlobs, repOverride := identifyMessageBlobs(cache, rep)
			if repOverride != "" {
				rep.Body.Content = repOverride
			}
			if err := json.NewEncoder(w).Encode(graph.FormatMessageJSON(rep, repBlobs)); err != nil {
				return err
			}
		}
		return nil
	}

	rootBlobs, rootOverride := identifyMessageBlobs(cache, root)
	if rootOverride != "" {
		root.Body.Content = rootOverride
	}
	fmt.Fprint(w, formatMsgMaybePrettyWithBlobs(root, containerRef, pretty, buildAttBlobIDs(root, rootBlobs), rootBlobs))
	for _, rep := range replies {
		repBlobs, repOverride := identifyMessageBlobs(cache, rep)
		if repOverride != "" {
			rep.Body.Content = repOverride
		}
		fmt.Fprint(w, formatMsgMaybePrettyWithBlobs(rep, containerRef, pretty, buildAttBlobIDs(rep, repBlobs), repBlobs))
	}
	return nil
}

// ---------------------------------------------------------------------------
// RefChannelReply
// ---------------------------------------------------------------------------

func readChannelReply(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON, pretty, origID bool, profile string, cache *idcache.Cache) error {
	pc := planea.NewClient(profile)
	root, reply, err := planea.GetChannelReply(ctx, pc, profile, r.TeamID, r.ChannelID, r.MessageID, r.ReplyID)
	if err != nil {
		return err
	}

	containerRef := "channel:" + shortRef(r.ChannelID, origID)

	rootBlobs, rootOverride := identifyMessageBlobs(cache, root)
	if rootOverride != "" {
		root.Body.Content = rootOverride
	}

	if asJSON {
		if err := json.NewEncoder(w).Encode(graph.FormatMessageJSON(root, rootBlobs)); err != nil {
			return err
		}
		if reply.ID != "" {
			replyBlobs, replyOverride := identifyMessageBlobs(cache, reply)
			if replyOverride != "" {
				reply.Body.Content = replyOverride
			}
			return json.NewEncoder(w).Encode(graph.FormatMessageJSON(reply, replyBlobs))
		}
		return nil
	}

	fmt.Fprint(w, formatMsgMaybePrettyWithBlobs(root, containerRef, pretty, buildAttBlobIDs(root, rootBlobs), rootBlobs))
	if reply.ID != "" {
		replyBlobs, replyOverride := identifyMessageBlobs(cache, reply)
		if replyOverride != "" {
			reply.Body.Content = replyOverride
		}
		fmt.Fprint(w, formatMsgMaybePrettyWithBlobs(reply, containerRef, pretty, buildAttBlobIDs(reply, replyBlobs), replyBlobs))
	}
	return nil
}

// ---------------------------------------------------------------------------
// RefEvent
// ---------------------------------------------------------------------------

func readEvent(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON bool, showBody bool, cache *idcache.Cache, origID bool) error {
	e, err := graph.GetCalendarEvent(ctx, c, r.EventID)
	if err != nil {
		return err
	}

	if cache != nil {
		cache.UpsertSilent(idcache.Entry{
			ShortID:  idcache.ShortID(e.ID),
			Kind:     idcache.KindMeeting,
			NativeID: e.ID,
			Display:  e.Subject,
			LastSeen: time.Now(),
		})
	}

	if asJSON {
		return json.NewEncoder(w).Encode(e)
	}

	start := graph.EventStartTime(e)
	startStr := "(unknown)"
	if !start.IsZero() {
		startStr = start.Local().Format("2006-01-02 15:04")
	}

	fmt.Fprintf(w, "Subject:   %s\n", e.Subject)
	fmt.Fprintf(w, "Time:      %s\n", startStr)
	fmt.Fprintf(w, "Organizer: %s <%s>\n",
		e.Organizer.EmailAddress.Name,
		e.Organizer.EmailAddress.Address,
	)
	fmt.Fprintf(w, "Response:  %s\n", graph.MyResponseLabel(e))

	if len(e.Attendees) > 0 {
		fmt.Fprintln(w, "Attendees:")
		for _, a := range e.Attendees {
			fmt.Fprintf(w, "    %s <%s>  [%s]\n",
				a.EmailAddress.Name, a.EmailAddress.Address, a.Status.Response)
		}
	}

	if showBody && e.Body != nil && e.Body.Content != "" {
		body := e.Body.Content
		if e.Body.ContentType == "html" {
			body = graph.HTMLToText(body)
		}
		if body != "" {
			fmt.Fprintf(w, "Body:\n%s\n", body)
		}
	}

	joinURL := e.OnlineMeetingURL
	if e.OnlineMeeting != nil && e.OnlineMeeting.JoinURL != "" {
		joinURL = e.OnlineMeeting.JoinURL
	}
	if joinURL != "" {
		fmt.Fprintf(w, "Join:      %s\n", joinURL)
		if chatID := graph.MeetingChatID(joinURL); chatID != "" {
			fmt.Fprintf(w, "    → teamscli meetings transcript chat:%s\n", shortRef(chatID, origID))
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// RefUser
// ---------------------------------------------------------------------------

func readUser(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON bool, cache *idcache.Cache, origID bool, profile string) error {
	u, err := graph.GetUser(ctx, c, r.UserID)
	if err != nil {
		return err
	}

	if cache != nil {
		cache.UpsertSilent(idcache.Entry{
			ShortID:  idcache.ShortID(u.ID),
			Kind:     idcache.KindUser,
			NativeID: u.ID,
			Display:  u.DisplayName,
			UPN:      u.UserPrincipalName,
			LastSeen: time.Now(),
		})
	}

	// Attempt Plane A enrichment; failures are non-fatal.
	var prof planea.ShortProfile
	var org []planea.OrgChartEntry
	var planeAErr error

	pc := planea.NewClient(profile)
	sm := planea.NewSnapshotManager(profile, pc)
	snap, snapErr := sm.Get(ctx)
	if snapErr != nil {
		planeAErr = snapErr
	} else if snap.Region != "" {
		var err error
		prof, err = planea.FetchShortProfile(ctx, pc, snap.Region, r.UserID)
		if err != nil && !errors.Is(err, planea.ErrNotFound) {
			planeAErr = err
		}
	}
	if planeAErr == nil && snap.Region != "" {
		mri := prof.MRI
		if mri == "" {
			mri = "8:orgid:" + u.ID
		}
		var err error
		if org, err = planea.FetchOrgChart(ctx, pc, snap.Region, mri); err != nil {
			planeAErr = err
		}

		// Remove peers (same-level colleagues) and the subject user themselves.
		// The endpoint returns the entire team context: managers (managerLevel >= 1),
		// the subject (objectId == u.ID), and peers (userClassification == "Peer").
		// Only the manager chain is meaningful here.
		filtered := org[:0]
		for _, e := range org {
			if e.ObjectID == u.ID || e.UserClassification == "Peer" {
				continue
			}
			filtered = append(filtered, e)
		}
		org = filtered

		// Side-effect: populate idcache for all org-chart entries so that
		// "→ teamscli read user:<short>" follow-ups resolve without re-fetching.
		if cache != nil {
			for _, e := range org {
				if e.ObjectID == "" || e.UserPrincipalName == "" {
					continue
				}
				cache.UpsertSilent(idcache.Entry{
					ShortID:  idcache.ShortID(e.ObjectID),
					Kind:     idcache.KindUser,
					NativeID: e.ObjectID,
					Display:  e.DisplayName,
					UPN:      e.UserPrincipalName,
					LastSeen: time.Now(),
				})
			}
		}
	}

	if asJSON {
		if planeAErr != nil {
			slog.Warn("read user: Plane A unavailable; showing Graph fields only", "err", planeAErr)
		}
		return renderUserJSON(w, u, prof, org)
	}
	if planeAErr != nil {
		fmt.Fprintf(w, "[stderr] read user: Plane A unavailable (%v); showing Graph fields only (no org chart, title, department)\n", planeAErr)
	}
	renderUserText(w, u, prof, org, origID)
	return nil
}

// renderUserText writes plain-text user output.
func renderUserText(w io.Writer, u graph.User, prof planea.ShortProfile, org []planea.OrgChartEntry, origID bool) {
	const labelWidth = 12
	field := func(label, value string) {
		if value != "" {
			fmt.Fprintf(w, "%-*s %s\n", labelWidth, label+":", value)
		}
	}

	field("Name", u.DisplayName)
	field("UPN", u.UserPrincipalName)
	// Prefer Graph mail field; fall back to Plane A email.
	mail := u.Mail
	if mail == "" {
		mail = prof.Email
	}
	field("Mail", mail)
	// Prefer Plane A jobTitle (richer); fall back to Graph.
	title := prof.JobTitle
	if title == "" {
		title = u.JobTitle
	}
	field("Title", title)
	field("Department", prof.Department)
	field("Office", prof.UserLocation)
	field("Company", prof.CompanyName)

	// MRI: use Plane A value when available; otherwise construct from Graph ID.
	mri := prof.MRI
	if mri == "" && u.ID != "" {
		mri = "8:orgid:" + u.ID
	}
	field("MRI", mri)

	// Partition org chart into managers (level >= 1) and direct reports (level == 0).
	var chain []planea.OrgChartEntry
	var reports []planea.OrgChartEntry
	for _, e := range org {
		if e.ManagerLevel >= 1 {
			chain = append(chain, e)
		} else {
			reports = append(reports, e)
		}
	}

	managerPrefix := func(lvl, maxLevel int) string {
		dist := maxLevel - lvl // 0 = Board, 1 = one below Board, …
		switch dist {
		case 0:
			return "Board:"
		default:
			return fmt.Sprintf("L%d:", dist)
		}
	}

	if len(chain) > 0 {
		fmt.Fprintf(w, "\nManager chain (closest first):\n")
		maxLevel := 0
		for _, e := range chain {
			if e.ManagerLevel > maxLevel {
				maxLevel = e.ManagerLevel
			}
		}
		// Compute max display-name length in chain for column alignment.
		maxName := 0
		for _, e := range chain {
			if n := len(e.DisplayName); n > maxName {
				maxName = n
			}
		}
		// Prefix column: 8 chars wide (accommodates "Board:  " and "L10:    ").
		const prefixWidth = 8
		for _, e := range chain {
			prefix := managerPrefix(e.ManagerLevel, maxLevel)
			dept := ""
			if e.Department != "" {
				dept = "  [" + e.Department + "]"
			}
			fmt.Fprintf(w, "  %-*s %-*s %s%s%s\n",
				prefixWidth, prefix, maxName, e.DisplayName, e.Email, dept, orgEntryHint(e, origID))
		}
	}

	if len(reports) > 0 {
		fmt.Fprintf(w, "\nDirect reports (%d):\n", len(reports))
		maxName := 0
		for _, e := range reports {
			if n := len(e.DisplayName); n > maxName {
				maxName = n
			}
		}
		for _, e := range reports {
			dept := ""
			if e.Department != "" {
				dept = "  [" + e.Department + "]"
			}
			fmt.Fprintf(w, "  %-*s %s%s%s\n", maxName, e.DisplayName, e.Email, dept, orgEntryHint(e, origID))
		}
	}
}

// orgEntryHint returns the inline drill-down for one org-chart row, or "" when
// the entry carries no object ID.
func orgEntryHint(e planea.OrgChartEntry, origID bool) string {
	if e.ObjectID == "" {
		return ""
	}
	return "  → teamscli read user:" + shortRef(e.ObjectID, origID)
}

// renderUserJSON writes a JSON object for the user, as a strict superset of
// the pre-Plane-A schema. The six original fields are always present and
// unconditionally sourced from Graph. Plane A scalar keys are omitted when empty.
// manager_chain and direct_reports are omitted entirely when org is nil.
func renderUserJSON(w io.Writer, u graph.User, prof planea.ShortProfile, org []planea.OrgChartEntry) error {
	// Build ordered map using a slice to preserve insertion order.
	// json.Encoder on map[string]any does not guarantee order; use ordered encoding.
	// We use json.RawMessage assembly for correctness.

	type kv struct {
		key string
		val any
	}
	fields := []kv{
		{"id", u.ID},
		{"short_id", idcache.KindedShortID(idcache.KindUser, u.ID)},
		{"displayName", u.DisplayName},
		{"userPrincipalName", u.UserPrincipalName},
		{"mail", u.Mail},
		{"jobTitle", u.JobTitle},
	}

	// Append Plane A scalar fields when non-empty.
	appendStr := func(key, value string) {
		if value != "" {
			fields = append(fields, kv{key, value})
		}
	}
	appendStr("department", prof.Department)
	appendStr("officeLocation", prof.UserLocation)
	appendStr("companyName", prof.CompanyName)
	appendStr("givenName", prof.GivenName)
	appendStr("surname", prof.Surname)

	// MRI: prefer Plane A; fall back to constructed value.
	mri := prof.MRI
	if mri == "" && u.ID != "" {
		mri = "8:orgid:" + u.ID
	}
	appendStr("mri", mri)

	// Org chart arrays — only when org is non-nil (Plane A was available).
	if org != nil {
		type chainEntry map[string]any
		var managerChain []chainEntry
		var directReports []chainEntry

		for _, e := range org {
			obj := chainEntry{
				"displayName":       e.DisplayName,
				"userPrincipalName": e.UserPrincipalName,
				"email":             e.Email,
				"mri":               e.MRI,
				"short_id":          idcache.KindedShortID(idcache.KindUser, e.ObjectID),
			}
			if e.JobTitle != "" {
				obj["jobTitle"] = e.JobTitle
			}
			if e.Department != "" {
				obj["department"] = e.Department
			}
			if e.ManagerLevel >= 1 {
				obj["level"] = e.ManagerLevel
				managerChain = append(managerChain, obj)
			} else {
				directReports = append(directReports, obj)
			}
		}
		if managerChain == nil {
			managerChain = []chainEntry{}
		}
		if directReports == nil {
			directReports = []chainEntry{}
		}
		fields = append(fields, kv{"manager_chain", managerChain})
		fields = append(fields, kv{"direct_reports", directReports})
	}

	// Encode as a JSON object preserving field order via manual raw-byte assembly.

	// Build a raw JSON object manually to preserve key order.
	out := make(map[string]json.RawMessage, len(fields))
	order := make([]string, 0, len(fields))
	for _, f := range fields {
		raw, err := json.Marshal(f.val)
		if err != nil {
			return fmt.Errorf("renderUserJSON: marshal %q: %w", f.key, err)
		}
		out[f.key] = raw
		order = append(order, f.key)
	}

	// Write opening brace, fields in insertion order, closing brace.
	if _, err := fmt.Fprint(w, "{"); err != nil {
		return err
	}
	for i, key := range order {
		keyJSON, _ := json.Marshal(key)
		if i > 0 {
			if _, err := fmt.Fprint(w, ","); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "%s:%s", keyJSON, out[key]); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(w, "}")
	return err
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// RefMail
// ---------------------------------------------------------------------------

func readMail(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON bool, origID bool, cache *idcache.Cache) error {
	msg, err := graph.GetMessage(ctx, c, r.MailID, false)
	if err != nil {
		return err
	}
	graph.UpsertMailIDs(cache, msg)

	if asJSON {
		j := graph.FormatMailMessageJSON(msg, true, false)
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		return enc.Encode(j)
	}

	var attachments []graph.MailAttachment
	if msg.HasAttachments {
		attachments, _ = graph.ListAttachments(ctx, c, r.MailID)
	}
	graph.FormatMailShow(w, msg, attachments, cache, origID)
	return nil
}

// ---------------------------------------------------------------------------
// RefMailThread
// ---------------------------------------------------------------------------

func readMailThread(ctx context.Context, c *graph.Client, w io.Writer, r graph.Ref, asJSON bool, origID bool, cache *idcache.Cache) error {
	opts := graph.ListThreadOptions{ConversationID: r.ThreadID}
	msgs, nextLink, err := graph.ListThread(ctx, c, opts)
	if err != nil {
		return err
	}
	for _, m := range msgs {
		graph.UpsertMailIDs(cache, m)
	}

	// Store nextLink as a short opaque cursor before emitting.
	emitCursor := nextLink
	if cache != nil && nextLink != "" {
		if short := cache.StoreCursor(nextLink); short != "" {
			emitCursor = "cursor:" + short
		}
	}

	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		for _, m := range msgs {
			j := graph.FormatMailMessageJSON(m, true, false)
			if err := enc.Encode(j); err != nil {
				return err
			}
		}
		return graph.WritePagination(w, emitCursor)
	}

	graph.FormatMailThread(w, msgs, emitCursor, cache, origID, opts.Limit)
	return nil
}
