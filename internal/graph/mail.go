package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/cgrossde/teamscli/internal/idcache"
)

// MailAddress holds a display name and SMTP address for an email sender/recipient.
type MailAddress struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// mailEmailAddress is the Graph API shape: {"emailAddress": {"name":..., "address":...}}
type mailEmailAddress struct {
	EmailAddress struct {
		Name    string `json:"name"`
		Address string `json:"address"`
	} `json:"emailAddress"`
}

// MailMessage represents one Outlook message from the Graph API.
// All fields are populated from mailMessageRaw.toMailMessage().
type MailMessage struct {
	ID             string        `json:"id"`
	ConversationID string        `json:"conversationId"`
	Subject        string        `json:"subject"`
	IsRead         bool          `json:"isRead"`
	HasAttachments bool          `json:"hasAttachments"`
	BodyPreview    string        `json:"bodyPreview"`
	ReceivedAt     time.Time     `json:"-"`
	From           MailAddress   `json:"-"`
	ToRecipients   []MailAddress `json:"-"`
	CcRecipients   []MailAddress `json:"-"`
	Body           string        `json:"-"` // Markdown (or raw HTML when --html)
	// ThreadCount is populated by ListMessages (dedup query).
	ThreadCount int `json:"-"`
}

// mailMessageRaw is the wire shape returned by Graph for a single message.
type mailMessageRaw struct {
	ID               string             `json:"id"`
	ConversationID   string             `json:"conversationId"`
	Subject          string             `json:"subject"`
	IsRead           bool               `json:"isRead"`
	HasAttachments   bool               `json:"hasAttachments"`
	BodyPreview      string             `json:"bodyPreview"`
	ReceivedDateTime string             `json:"receivedDateTime"`
	From             mailEmailAddress   `json:"from"`
	ToRecipients     []mailEmailAddress `json:"toRecipients"`
	CcRecipients     []mailEmailAddress `json:"ccRecipients"`
	Body             struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	} `json:"body"`
}

// toMailMessage converts a raw Graph message to a MailMessage.
func (r mailMessageRaw) toMailMessage() MailMessage {
	m := MailMessage{
		ID:             r.ID,
		ConversationID: r.ConversationID,
		Subject:        r.Subject,
		IsRead:         r.IsRead,
		HasAttachments: r.HasAttachments,
		BodyPreview:    r.BodyPreview,
	}
	// Parse receivedDateTime (RFC3339 / ISO8601).
	if t, err := time.Parse(time.RFC3339, r.ReceivedDateTime); err == nil {
		m.ReceivedAt = t
	} else if t, err := time.Parse("2006-01-02T15:04:05Z", r.ReceivedDateTime); err == nil {
		m.ReceivedAt = t
	}
	m.From = MailAddress{Name: r.From.EmailAddress.Name, Address: r.From.EmailAddress.Address}
	for _, t := range r.ToRecipients {
		m.ToRecipients = append(m.ToRecipients, MailAddress{Name: t.EmailAddress.Name, Address: t.EmailAddress.Address})
	}
	for _, c := range r.CcRecipients {
		m.CcRecipients = append(m.CcRecipients, MailAddress{Name: c.EmailAddress.Name, Address: c.EmailAddress.Address})
	}
	// Convert body: HTML → Markdown; text → use as-is.
	ct := strings.ToLower(r.Body.ContentType)
	if ct == "html" {
		m.Body = HTMLToMarkdown(r.Body.Content)
	} else {
		m.Body = r.Body.Content
	}
	return m
}

// mailListResponse is the OData envelope for a collection of messages.
type mailListResponse struct {
	Value    []mailMessageRaw `json:"value"`
	NextLink string           `json:"@odata.nextLink"`
	Count    int              `json:"@odata.count"`
}

// MailAttachment holds the name of a message attachment (lightweight — no MIME body).
type MailAttachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// mailAttachmentListResponse is the OData envelope for a collection of attachments.
type mailAttachmentListResponse struct {
	Value []MailAttachment `json:"value"`
}

// MailFolder is one Outlook mail folder from GET /me/mailFolders.
type MailFolder struct {
	ID               string `json:"id"`
	DisplayName      string `json:"displayName"`
	TotalItemCount   int    `json:"totalItemCount"`
	UnreadItemCount  int    `json:"unreadItemCount"`
	ChildFolderCount int    `json:"childFolderCount"`
}

type mailFolderListResponse struct {
	Value    []MailFolder `json:"value"`
	NextLink string       `json:"@odata.nextLink"`
}

// FolderNode is one folder plus its depth in a recursive walk (0 = top level).
type FolderNode struct {
	Folder MailFolder
	Depth  int
}

// ListMessagesOptions controls the behaviour of ListMessages.
type ListMessagesOptions struct {
	Since       time.Time
	Before      time.Time
	Unread      bool
	Limit       int
	Cursor      string // raw @odata.nextLink URL from a previous call
	Folder      string // Graph well-known folder ID (e.g. "sentitems"); empty = /me/messages
	FolderLabel string // presentation-only: the user's original --in token (e.g. "folder:1a2b3c4d")
	FolderTotal int    // total item count in the folder; 0 = unknown (no --in, or inbox)
}

// ListMessages fetches inbox messages, deduplicating by conversation.
// Only the newest message of each conversation is returned; ThreadCount is
// set to the number of messages in that conversation.
//
// Default limit: 20. Results are newest-first.
func ListMessages(ctx context.Context, c *Client, opts ListMessagesOptions) ([]MailMessage, string, error) {
	if opts.Limit <= 0 {
		opts.Limit = 20
	}

	// If caller provided a cursor (raw nextLink), use it directly.
	var path string
	if opts.Cursor != "" {
		path = opts.Cursor
	} else {
		path = buildListMessagesURL(opts)
	}

	var resp mailListResponse
	if err := c.Get(ctx, path, &resp); err != nil {
		return nil, "", fmt.Errorf("mail list: %w", err)
	}

	// Deduplicate by conversationId, keeping the newest per thread.
	// Also track how many messages we've seen per conversation.
	type entry struct {
		msg   MailMessage
		count int
	}
	seen := make(map[string]*entry)
	order := make([]string, 0, len(resp.Value))

	for _, raw := range resp.Value {
		m := raw.toMailMessage()
		if e, ok := seen[m.ConversationID]; ok {
			e.count++
			// Keep the newer message.
			if m.ReceivedAt.After(e.msg.ReceivedAt) {
				e.msg = m
			}
		} else {
			seen[m.ConversationID] = &entry{msg: m, count: 1}
			order = append(order, m.ConversationID)
		}
	}

	// We need the actual thread counts for each conversation. The dedup above
	// only counts messages returned in this page, which may not be complete
	// for a conversation. Request the actual count per conversation via
	// $filter=conversationId eq '...'&$count=true for each unique thread found.
	// To avoid N+1 requests, we accept a known limitation: threadCount reflects
	// the count of messages matching the same filter window. This is documented.
	// For simplicity and performance, we use the count from the dedup result.

	msgs := make([]MailMessage, 0, len(order))
	for _, cid := range order {
		e := seen[cid]
		e.msg.ThreadCount = e.count
		msgs = append(msgs, e.msg)
	}

	return msgs, resp.NextLink, nil
}

// buildListMessagesURL constructs the Graph API URL for listing inbox messages.
func buildListMessagesURL(opts ListMessagesOptions) string {
	var filters []string

	if opts.Unread {
		filters = append(filters, "isRead eq false")
	}
	if !opts.Since.IsZero() {
		filters = append(filters, "receivedDateTime ge "+opts.Since.UTC().Format(time.RFC3339))
	}
	if !opts.Before.IsZero() {
		filters = append(filters, "receivedDateTime le "+opts.Before.UTC().Format(time.RFC3339))
	}

	q := url.Values{}
	q.Set("$select", "id,conversationId,subject,isRead,hasAttachments,bodyPreview,receivedDateTime,from,toRecipients,ccRecipients")
	q.Set("$orderby", "receivedDateTime desc")
	q.Set("$top", fmt.Sprintf("%d", opts.Limit))
	if len(filters) > 0 {
		q.Set("$filter", strings.Join(filters, " and "))
	}

	basePath := "/me/messages"
	if opts.Folder != "" {
		basePath = "/me/mailFolders/" + url.PathEscape(opts.Folder) + "/messages"
	}
	return basePath + "?" + q.Encode()
}

// GetMessage fetches a single message by its native Exchange item ID.
// The body is always requested as HTML and converted to Markdown.
// If rawHTML is true, the raw HTML body is returned instead.
func GetMessage(ctx context.Context, c *Client, msgID string, rawHTML bool) (MailMessage, error) {
	path := "/me/messages/" + url.PathEscape(msgID) +
		"?$select=id,conversationId,subject,isRead,hasAttachments,bodyPreview,receivedDateTime,from,toRecipients,ccRecipients,body"

	var raw mailMessageRaw
	if err := c.Get(ctx, path, &raw); err != nil {
		return MailMessage{}, fmt.Errorf("mail show: %w", err)
	}

	m := raw.toMailMessage()
	if rawHTML {
		// Override body with raw HTML.
		m.Body = raw.Body.Content
	}
	return m, nil
}

// ListAttachments fetches only the names (not MIME bodies) of attachments for
// a message. Returns an empty slice when hasAttachments is false.
func ListAttachments(ctx context.Context, c *Client, msgID string) ([]MailAttachment, error) {
	path := "/me/messages/" + url.PathEscape(msgID) + "/attachments?$select=id,name"

	var resp mailAttachmentListResponse
	if err := c.Get(ctx, path, &resp); err != nil {
		return nil, fmt.Errorf("mail attachments: %w", err)
	}
	return resp.Value, nil
}

// ListThreadOptions controls the behaviour of ListThread.
type ListThreadOptions struct {
	ConversationID string
	Limit          int
	Cursor         string // raw @odata.nextLink
}

// ListThread fetches all messages in a conversation, sorted oldest → newest
// client-side (Graph does not allow $orderby with $filter=conversationId).
// Quote chains are stripped from each message body.
//
// Default limit: 50. Follows nextLink automatically up to 5 pages before
// emitting a cursor for the caller to paginate.
func ListThread(ctx context.Context, c *Client, opts ListThreadOptions) ([]MailMessage, string, error) {
	if opts.Limit <= 0 {
		opts.Limit = 50
	}

	var path string
	if opts.Cursor != "" {
		path = opts.Cursor
	} else {
		q := url.Values{}
		q.Set("$filter", fmt.Sprintf("conversationId eq '%s'", opts.ConversationID))
		q.Set("$select", "id,conversationId,subject,isRead,hasAttachments,bodyPreview,receivedDateTime,from,toRecipients,ccRecipients,body")
		q.Set("$top", fmt.Sprintf("%d", opts.Limit))
		path = "/me/messages?" + q.Encode()
	}

	var all []MailMessage
	nextLink := ""

	// Auto-follow up to 5 pages (covers virtually all real email threads).
	for page := 0; page < 5; page++ {
		var resp mailListResponse
		if err := c.Get(ctx, path, &resp); err != nil {
			return nil, "", fmt.Errorf("mail thread: %w", err)
		}
		for _, raw := range resp.Value {
			m := raw.toMailMessage()
			m.Body = stripQuotedReplies(m.Body)
			all = append(all, m)
		}
		if resp.NextLink == "" {
			break
		}
		if page == 4 {
			// Emit a cursor so the caller can continue.
			nextLink = resp.NextLink
			break
		}
		path = resp.NextLink
	}

	// Sort oldest → newest client-side (Graph rejects $orderby + $filter on conversationId).
	sort.Slice(all, func(i, j int) bool {
		return all[i].ReceivedAt.Before(all[j].ReceivedAt)
	})

	return all, nextLink, nil
}

// ListFolders returns the user's top-level mail folders (GET /me/mailFolders).
// includeHidden controls the includeHiddenFolders query param.
// Results follow @odata.nextLink up to 10 pages.
func ListFolders(ctx context.Context, c *Client, includeHidden bool) ([]MailFolder, error) {
	path := "/me/mailFolders?$select=id,displayName,totalItemCount,unreadItemCount,childFolderCount&$top=100"
	if includeHidden {
		path += "&includeHiddenFolders=true"
	}
	var folders []MailFolder
	for range 10 {
		var resp mailFolderListResponse
		if err := c.Get(ctx, path, &resp); err != nil {
			return nil, fmt.Errorf("mail folders: %w", err)
		}
		folders = append(folders, resp.Value...)
		if resp.NextLink == "" {
			break
		}
		path = resp.NextLink
	}
	return folders, nil
}

// GetFolder fetches a single mail folder by its Graph folder ID.
// Returns the folder's display name and item counts.
func GetFolder(ctx context.Context, c *Client, folderID string) (MailFolder, error) {
	path := "/me/mailFolders/" + url.PathEscape(folderID) +
		"?$select=id,displayName,totalItemCount,unreadItemCount,childFolderCount"
	var f MailFolder
	if err := c.Get(ctx, path, &f); err != nil {
		return MailFolder{}, fmt.Errorf("mail folder: %w", err)
	}
	return f, nil
}

// MaxWalkFolders is the cap on total folders fetched by WalkFolders.
const MaxWalkFolders = 200

// ListChildFolders returns the immediate child folders of parentID
// (GET /me/mailFolders/{id}/childFolders). Follows @odata.nextLink up to 10 pages.
func ListChildFolders(ctx context.Context, c *Client, parentID string, includeHidden bool) ([]MailFolder, error) {
	path := "/me/mailFolders/" + url.PathEscape(parentID) + "/childFolders?$select=id,displayName,totalItemCount,unreadItemCount,childFolderCount&$top=100"
	if includeHidden {
		path += "&includeHiddenFolders=true"
	}
	var folders []MailFolder
	for range 10 {
		var resp mailFolderListResponse
		if err := c.Get(ctx, path, &resp); err != nil {
			return nil, fmt.Errorf("mail child folders: %w", err)
		}
		folders = append(folders, resp.Value...)
		if resp.NextLink == "" {
			break
		}
		path = resp.NextLink
	}
	return folders, nil
}

// WalkFolders returns the full folder tree in pre-order (parent before its
// children), each node annotated with its depth. Bounded to MaxWalkFolders
// total folders to keep Graph calls finite. includeHidden is threaded to
// every level.
func WalkFolders(ctx context.Context, c *Client, includeHidden bool) ([]FolderNode, error) {
	roots, err := ListFolders(ctx, c, includeHidden)
	if err != nil {
		return nil, fmt.Errorf("walk folders: %w", err)
	}

	var nodes []FolderNode
	var visit func(f MailFolder, depth int) error
	visit = func(f MailFolder, depth int) error {
		nodes = append(nodes, FolderNode{Folder: f, Depth: depth})
		if f.ChildFolderCount > 0 && len(nodes) < MaxWalkFolders {
			children, err := ListChildFolders(ctx, c, f.ID, includeHidden)
			if err != nil {
				return fmt.Errorf("walk folders: %w", err)
			}
			for _, child := range children {
				if len(nodes) >= MaxWalkFolders {
					break
				}
				if err := visit(child, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, f := range roots {
		if len(nodes) >= MaxWalkFolders {
			break
		}
		if err := visit(f, 0); err != nil {
			return nil, err
		}
	}
	return nodes, nil
}

// SearchMessagesOptions controls the behaviour of SearchMessages.
type SearchMessagesOptions struct {
	Query    string
	FromAddr string // client-side substring filter on sender address
	Folder   string // Graph folder name, e.g. "Sent Items" (default: all)
	Unread   bool
	Limit    int
}

// wellKnownFolderID maps common English display names to Graph well-known
// folder IDs. The well-known IDs work in any mailbox locale; display names
// are locale-sensitive and will fail in non-English tenants.
var wellKnownFolderID = map[string]string{
	"inbox":         "inbox",
	"sent":          "sentitems",
	"sent items":    "sentitems",
	"sentitems":     "sentitems",
	"drafts":        "drafts",
	"deleted":       "deleteditems",
	"deleted items": "deleteditems",
	"deleteditems":  "deleteditems",
	"junk":          "junkemail",
	"junk email":    "junkemail",
	"junkemail":     "junkemail",
	"spam":          "junkemail",
	"outbox":        "outbox",
	"archive":       "archive",
}

// WellKnownFolderID returns the locale-independent Graph folder ID for a
// common English folder name, and whether it was recognised.
func WellKnownFolderID(name string) (string, bool) {
	id, ok := wellKnownFolderID[strings.ToLower(name)]
	return id, ok
}

// SearchMessages searches the mailbox using the Graph $search parameter.
// The ConsistencyLevel: eventual header is required for $search.
func SearchMessages(ctx context.Context, c *Client, opts SearchMessagesOptions) ([]MailMessage, error) {
	if opts.Limit <= 0 {
		opts.Limit = 25
	}

	q := url.Values{}
	q.Set("$search", fmt.Sprintf("%q", opts.Query))
	q.Set("$select", "id,conversationId,subject,isRead,hasAttachments,bodyPreview,receivedDateTime,from,toRecipients,ccRecipients")
	q.Set("$top", fmt.Sprintf("%d", opts.Limit))
	if opts.Unread {
		q.Set("$filter", "isRead eq false")
	}

	var basePath string
	if opts.Folder != "" {
		// Resolve well-known folder name (locale-independent) when possible.
		folderID := opts.Folder
		if wk, ok := wellKnownFolderID[strings.ToLower(opts.Folder)]; ok {
			folderID = wk
		}
		basePath = fmt.Sprintf("/me/mailFolders/%s/messages", url.PathEscape(folderID))
	} else {
		basePath = "/me/messages"
	}
	path := basePath + "?" + q.Encode()

	// $search requires ConsistencyLevel: eventual.
	// We use a custom do call to inject the header.
	var resp mailListResponse
	if err := c.getWithConsistency(ctx, path, &resp); err != nil {
		return nil, fmt.Errorf("mail search: %w", err)
	}

	msgs := make([]MailMessage, 0, len(resp.Value))
	for _, raw := range resp.Value {
		m := raw.toMailMessage()
		// Client-side --from filter.
		if opts.FromAddr != "" && !strings.Contains(strings.ToLower(m.From.Address), strings.ToLower(opts.FromAddr)) {
			continue
		}
		msgs = append(msgs, m)
	}
	return msgs, nil
}

// MoveMessage moves a message to a destination folder and returns the moved
// message (Graph creates a new copy; the old message ID is no longer valid).
//
// destination accepts:
//   - a well-known English alias ("inbox", "archive", "deleted", "junk", etc.)
//   - a raw Graph folder ID (opaque Exchange string)
//
// The caller should discard any cached short-ID for msgID after a successful
// move, since Graph assigns a new native ID to the moved copy.
func MoveMessage(ctx context.Context, c *Client, msgID, destination string) (MailMessage, error) {
	// Resolve well-known alias; fall through to raw ID if not recognised.
	if canonical, ok := wellKnownFolderID[strings.ToLower(destination)]; ok {
		destination = canonical
	}
	req := struct {
		DestinationID string `json:"destinationId"`
	}{DestinationID: destination}

	var raw mailMessageRaw
	if err := c.Post(ctx, "/me/messages/"+msgID+"/move", req, &raw); err != nil {
		return MailMessage{}, fmt.Errorf("move message: %w", err)
	}
	return raw.toMailMessage(), nil
}

// ---------------------------------------------------------------------------
// Formatters — plain text
// ---------------------------------------------------------------------------

const mailRuler = "────────────────────────────────────────────────────────────────────────"

func readMarker(isRead bool) string {
	if isRead {
		return "✓"
	}
	return "●"
}

// FormatMailList formats a list of MailMessage objects as a plain-text listing.
// cmdName selects the header and pagination hint command:
// "teamscli mail sent" → "Sent Items"; anything else → "Inbox".
// The cache is used to produce short IDs; origID uses native IDs.
func FormatMailList(w io.Writer, msgs []MailMessage, nextLink string, cache *idcache.Cache, origID bool, opts ListMessagesOptions, cmdName string) {
	header := "Inbox"
	if opts.FolderLabel != "" {
		header = "Folder: " + opts.FolderLabel
	} else if cmdName == "teamscli mail sent" {
		header = "Sent Items"
	}
	if opts.FolderTotal > 0 {
		fmt.Fprintf(w, "%s · showing %d of %d message(s)\n", header, len(msgs), opts.FolderTotal)
	} else {
		fmt.Fprintf(w, "%s · %d conversation(s)\n", header, len(msgs))
	}
	for _, m := range msgs {
		fmt.Fprintf(w, "\n%s\n", mailRuler)
		msgRef := mailRef(m.ID, origID, cache)
		threadRef := threadRefStr(m.ConversationID, origID, cache)

		marker := readMarker(m.IsRead)
		fmt.Fprintf(w, "%s %s\n", marker, m.Subject)
		fmt.Fprintf(w, "  %s\n", formatMailAddr(m.From))
		fmt.Fprintf(w, "  %s\n", m.ReceivedAt.Local().Format("Mon, 02 Jan 2006 15:04"))
		fmt.Fprintf(w, "  → teamscli mail show %s\n", msgRef)
		if m.ThreadCount > 1 {
			fmt.Fprintf(w, "  → teamscli mail thread %s\n", threadRef)
		}
	}

	// Pagination footer.
	if nextLink != "" {
		hint := buildMailListNextHint(opts, nextLink, cmdName)
		label := "More messages available."
		if opts.FolderTotal > 0 {
			label = fmt.Sprintf("%d of %d messages shown — %d more available.", len(msgs), opts.FolderTotal, opts.FolderTotal-len(msgs))
		}
		fmt.Fprintf(w, "\n%s Fetch next page:\n→ %s\n", label, hint)
	}
}

// buildMailListNextHint reconstructs the next-page command with active flags.
// cmdName is e.g. "teamscli mail list" or "teamscli mail sent".
func buildMailListNextHint(opts ListMessagesOptions, cursor string, cmdName string) string {
	var parts []string
	parts = append(parts, cmdName)
	if opts.Unread {
		parts = append(parts, "--unread")
	}
	if !opts.Since.IsZero() {
		parts = append(parts, "--since", opts.Since.Format("2006-01-02"))
	}
	if !opts.Before.IsZero() {
		parts = append(parts, "--before", opts.Before.Format("2006-01-02"))
	}
	if opts.Limit > 0 && opts.Limit != 20 {
		parts = append(parts, "--limit", fmt.Sprintf("%d", opts.Limit))
	}
	if opts.FolderLabel != "" {
		parts = append(parts, "--in", opts.FolderLabel)
	}
	parts = append(parts, "--cursor", cursor)
	return strings.Join(parts, " ")
}

// FormatMailShow formats a single message for display (non-threaded).
// attachments is the list of attachment names (may be nil if hasAttachments=false).
func FormatMailShow(w io.Writer, m MailMessage, attachments []MailAttachment, cache *idcache.Cache, origID bool) {
	fmt.Fprintf(w, "%s\n", mailRuler)
	marker := readMarker(m.IsRead)
	fmt.Fprintf(w, "%s %s\n", marker, m.Subject)

	fmt.Fprintf(w, "From:    %s\n", formatMailAddrFull(m.From))
	if len(m.ToRecipients) > 0 {
		fmt.Fprintf(w, "To:      %s\n", formatRecipientList(m.ToRecipients, false))
	}
	if len(m.CcRecipients) > 0 {
		fmt.Fprintf(w, "Cc:      %s\n", formatRecipientList(m.CcRecipients, false))
	}

	ts := m.ReceivedAt.Local().Format("Mon, 02 Jan 2006 15:04:05 MST")
	fmt.Fprintf(w, "Date:    %s\n", ts)

	if m.HasAttachments {
		fmt.Fprintf(w, "Attach:  yes (%d file(s))\n", len(attachments))
		msgRef := mailRefBare(m.ID, origID, cache)
		for i, a := range attachments {
			fmt.Fprintf(w, "  → teamscli mail attachment mail:%s:%d   %s\n", msgRef, i+1, a.Name)
		}
	}
	fmt.Fprintf(w, "\n%s\n", m.Body)

	// Always emit thread hint — the conversation may have more messages.
	fmt.Fprintf(w, "\n%s\n", mailRuler)
	threadRef := threadRefStr(m.ConversationID, origID, cache)
	fmt.Fprintf(w, "  → teamscli mail thread %s\n", threadRef)
}

// FormatMailThread formats a slice of messages as a threaded conversation.
// Each message is numbered [N/total]. Quote chains have already been stripped
// by ListThread.
func FormatMailThread(w io.Writer, msgs []MailMessage, nextLink string, cache *idcache.Cache, origID bool, limit int) {
	total := len(msgs)
	for i, m := range msgs {
		fmt.Fprintf(w, "%s\n", mailRuler)
		marker := readMarker(m.IsRead)
		fmt.Fprintf(w, "[%d/%d] %s %s\n", i+1, total, marker, m.Subject)
		fmt.Fprintf(w, "From:    %s\n", formatMailAddrFull(m.From))
		if len(m.ToRecipients) > 0 {
			fmt.Fprintf(w, "To:      %s\n", formatRecipientList(m.ToRecipients, true))
		}
		if len(m.CcRecipients) > 0 {
			fmt.Fprintf(w, "Cc:      %s\n", formatRecipientList(m.CcRecipients, true))
		}
		ts := m.ReceivedAt.Local().Format("Mon, 02 Jan 2006 15:04:05 MST")
		fmt.Fprintf(w, "Date:    %s\n", ts)
		fmt.Fprintf(w, "\n%s\n", m.Body)
	}
	if nextLink != "" {
		fmt.Fprintf(w, "\n→ teamscli mail thread --cursor %s\n", nextLink)
	}
}

// FormatMailSearch formats search results.
func FormatMailSearch(w io.Writer, msgs []MailMessage, query string, cache *idcache.Cache, origID bool) {
	fmt.Fprintf(w, "%d result(s) for %q:\n", len(msgs), query)
	for _, m := range msgs {
		fmt.Fprintf(w, "\n%s\n", mailRuler)
		marker := readMarker(m.IsRead)
		fmt.Fprintf(w, "%s %s\n", marker, m.Subject)
		ts := m.ReceivedAt.Local().Format("Mon, 02 Jan 2006 15:04")
		fmt.Fprintf(w, "  %s  ·  %s\n", m.From.Name, ts)
		// Show a snippet from bodyPreview.
		if m.BodyPreview != "" {
			snippet := m.BodyPreview
			if len(snippet) > 120 {
				snippet = snippet[:120]
			}
			fmt.Fprintf(w, "  …%s…\n", snippet)
		}
		msgRef := mailRef(m.ID, origID, cache)
		fmt.Fprintf(w, "  → teamscli mail show %s\n", msgRef)
	}
}

// FormatMailFolders formats a list of MailFolder objects as a plain-text listing.
// Each folder line shows name, counts, subfolder count, and its short ID inline.
// One example hint per navigation action at the end.
// parentLabel: when non-empty the header reads "Child folders of <parentLabel>";
// when empty the header reads "Mail folders". cache is used to produce short IDs;
// origID emits native IDs instead.
func FormatMailFolders(w io.Writer, folders []MailFolder, cache *idcache.Cache, origID bool, parentLabel string) {
	if parentLabel == "" {
		fmt.Fprintf(w, "Mail folders · %d folder(s)\n\n", len(folders))
	} else {
		fmt.Fprintf(w, "Child folders of %s · %d folder(s)\n\n", parentLabel, len(folders))
	}

	// Pre-compute refs, sub strings, and column widths so (id:…) stays aligned.
	refs := make([]string, len(folders))
	subs := make([]string, len(folders))
	maxTotalW, maxUnreadW, maxSubLen := 1, 1, 0
	for i, f := range folders {
		refs[i] = folderRef(f.ID, origID, cache)
		if f.ChildFolderCount > 0 {
			subs[i] = fmt.Sprintf("  %d subfolder(s)", f.ChildFolderCount)
		}
		if n := len(fmt.Sprintf("%d", f.TotalItemCount)); n > maxTotalW {
			maxTotalW = n
		}
		if n := len(fmt.Sprintf("%d", f.UnreadItemCount)); n > maxUnreadW {
			maxUnreadW = n
		}
		if len(subs[i]) > maxSubLen {
			maxSubLen = len(subs[i])
		}
	}

	// Table: name + counts (widths normalised) + subfolder count (padded) + aligned id.
	for i, f := range folders {
		fmt.Fprintf(w, "%-24s %*d total  %*d unread%-*s  (id: %s)\n",
			f.DisplayName,
			maxTotalW, f.TotalItemCount,
			maxUnreadW, f.UnreadItemCount,
			maxSubLen, subs[i],
			refs[i])
	}

	// One drill-down example using the first folder.
	if len(folders) > 0 {
		fmt.Fprintf(w, "\nTo list messages in a folder:\n  → teamscli mail list --in %s  # %s\n",
			refs[0], folders[0].DisplayName)
	}

	// Navigation examples — pick the first folder with children for the --parent example.
	if len(folders) > 0 {
		exampleRef, exampleName := refs[0], folders[0].DisplayName
		for i, f := range folders {
			if f.ChildFolderCount > 0 {
				exampleRef, exampleName = refs[i], f.DisplayName
				break
			}
		}
		fmt.Fprintf(w, "\nTo list a folder's subfolders:\n  → teamscli mail folders --parent %s  # %s\n",
			exampleRef, exampleName)
		fmt.Fprintf(w, "\nTo list the entire folder tree:\n  → teamscli mail folders --recursive\n")
	}
}

// FormatMailFolderTree renders a pre-order FolderNode slice as an ASCII tree.
// Connectors: ├── for non-last siblings, └── for the last child, │ for
// continuation lines. Subfolder counts and per-folder list hints are omitted.
func FormatMailFolderTree(w io.Writer, nodes []FolderNode, cache *idcache.Cache, origID bool) {
	fmt.Fprintf(w, "Mail folder tree · %d folder(s)\n\n", len(nodes))
	if len(nodes) == 0 {
		return
	}

	// For each node, determine whether it is the last child at its depth by
	// scanning forward: a node is last if the next node at depth <= its depth
	// has a strictly smaller depth (i.e. no more siblings follow at this level).
	isLast := make([]bool, len(nodes))
	for i, node := range nodes {
		isLast[i] = true
		for j := i + 1; j < len(nodes); j++ {
			if nodes[j].Depth == node.Depth {
				isLast[i] = false
				break
			}
			if nodes[j].Depth < node.Depth {
				break
			}
		}
	}

	// hasMore[d] tracks whether depth d still has open siblings below
	// the current position (drives │ continuation bars).
	hasMore := make([]bool, 64)

	// prefixWidth returns the rendered character width of the tree prefix
	// (ancestor bars + connector) for a node at the given depth/isLast.
	// depth-0 nodes have no prefix; depth-d nodes have (d-1)*4 + 4 chars.
	prefixWidth := func(depth int) int {
		if depth == 0 {
			return 0
		}
		return (depth-1)*4 + 4
	}

	// First pass: find max widths for name column, total count, and unread count.
	maxNameCol, maxTotalW, maxUnreadW := 0, 1, 1
	for _, node := range nodes {
		f := node.Folder
		if n := prefixWidth(node.Depth) + len(f.DisplayName); n > maxNameCol {
			maxNameCol = n
		}
		if n := len(fmt.Sprintf("%d", f.TotalItemCount)); n > maxTotalW {
			maxTotalW = n
		}
		if n := len(fmt.Sprintf("%d", f.UnreadItemCount)); n > maxUnreadW {
			maxUnreadW = n
		}
	}
	nameColWidth := maxNameCol + 2

	// Second pass: render.
	for i, node := range nodes {
		f := node.Folder
		d := node.Depth
		ref := folderRef(f.ID, origID, cache)

		hasMore[d] = !isLast[i]

		var label string
		if d == 0 {
			label = f.DisplayName
		} else {
			var prefix strings.Builder
			for lvl := 1; lvl < d; lvl++ {
				if hasMore[lvl] {
					prefix.WriteString("│   ")
				} else {
					prefix.WriteString("    ")
				}
			}
			connector := "├── "
			if isLast[i] {
				connector = "└── "
			}
			label = prefix.String() + connector + f.DisplayName
		}

		fmt.Fprintf(w, "%-*s  %*d total  %*d unread  id: %s\n",
			nameColWidth, label,
			maxTotalW, f.TotalItemCount,
			maxUnreadW, f.UnreadItemCount,
			ref)
	}

	if len(nodes) == MaxWalkFolders {
		fmt.Fprintf(w, "\n(tree truncated at %d folders)\n", MaxWalkFolders)
	}
}

// ---------------------------------------------------------------------------
// Formatters — JSON
// ---------------------------------------------------------------------------

// MailMessageJSON is the JSON-serialisable representation of a MailMessage.
type MailMessageJSON struct {
	ID                  string        `json:"id"`
	ShortID             string        `json:"short_id"`
	ConversationID      string        `json:"conversationId"`
	ConversationShortID string        `json:"conversation_short_id"`
	Subject             string        `json:"subject"`
	From                MailAddress   `json:"from"`
	ToRecipients        []MailAddress `json:"toRecipients,omitempty"`
	ReceivedDateTime    string        `json:"receivedDateTime"`
	IsRead              bool          `json:"isRead"`
	HasAttachments      bool          `json:"hasAttachments"`
	BodyPreview         string        `json:"bodyPreview,omitempty"`
	Body                string        `json:"body,omitempty"`
	ThreadCount         int           `json:"threadCount,omitempty"`
}

// FormatMailMessageJSON serialises one MailMessage as a JSON map.
// includeBody: include the full body (for show/thread); otherwise bodyPreview only.
// includeThread: include threadCount (for list).
func FormatMailMessageJSON(m MailMessage, includeBody bool, includeThread bool) MailMessageJSON {
	j := MailMessageJSON{
		ID:                  m.ID,
		ShortID:             idcache.KindedShortID(idcache.KindMail, m.ID),
		ConversationID:      m.ConversationID,
		ConversationShortID: idcache.KindedShortID(idcache.KindThread, m.ConversationID),
		Subject:             m.Subject,
		From:                m.From,
		ToRecipients:        m.ToRecipients,
		ReceivedDateTime:    m.ReceivedAt.UTC().Format(time.RFC3339),
		IsRead:              m.IsRead,
		HasAttachments:      m.HasAttachments,
	}
	if includeBody {
		j.Body = m.Body
	} else {
		j.BodyPreview = m.BodyPreview
	}
	if includeThread {
		j.ThreadCount = m.ThreadCount
	}
	return j
}

// WriteMailJSON serialises j to w as a single line of JSON.
func WriteMailJSON(w io.Writer, j MailMessageJSON) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(j)
}

// WritePagination writes a _pagination NDJSON trailer if nextLink is non-empty.
func WritePagination(w io.Writer, nextLink string) error {
	if nextLink == "" {
		return nil
	}
	type pag struct {
		Pagination struct {
			NextCursor string `json:"next_cursor"`
		} `json:"_pagination"`
	}
	var p pag
	p.Pagination.NextCursor = nextLink
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(p)
}

// UpsertMailIDs writes short IDs for both the message and its conversation
// into the cache (best-effort; errors silently ignored).
func UpsertMailIDs(cache *idcache.Cache, m MailMessage) {
	if cache == nil {
		return
	}
	cache.UpsertSilent(idcache.Entry{
		ShortID:  idcache.ShortID(m.ID),
		Kind:     idcache.KindMail,
		NativeID: m.ID,
		Display:  m.Subject,
	})
	if m.ConversationID != "" {
		cache.UpsertSilent(idcache.Entry{
			ShortID:  idcache.ShortID(m.ConversationID),
			Kind:     idcache.KindThread,
			NativeID: m.ConversationID,
			Display:  m.Subject,
		})
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// mailRef returns "mail:<shortOrNative>" for use in drill-down hints.
func mailRef(nativeID string, origID bool, cache *idcache.Cache) string {
	return "mail:" + mailRefBare(nativeID, origID, cache)
}

// mailRefBare returns just the ID portion (no "mail:" prefix).
func mailRefBare(nativeID string, origID bool, cache *idcache.Cache) string {
	if origID {
		return nativeID
	}
	return idcache.ShortID(nativeID)
}

// threadRefStr returns "thread:<shortOrNative>" for use in drill-down hints.
func threadRefStr(convID string, origID bool, cache *idcache.Cache) string {
	if origID {
		return "thread:" + convID
	}
	return "thread:" + idcache.ShortID(convID)
}

// folderRef returns "folder:<shortOrNative>" for drill-down hints.
func folderRef(nativeID string, origID bool, cache *idcache.Cache) string {
	if origID {
		return "folder:" + nativeID
	}
	return "folder:" + idcache.ShortID(nativeID)
}

// formatMailAddr formats a MailAddress as "Name <address>" or just "Name".
func formatMailAddr(a MailAddress) string {
	if a.Address == "" {
		return a.Name
	}
	return fmt.Sprintf("%s <%s>", a.Name, a.Address)
}

// formatMailAddrFull always includes the address.
func formatMailAddrFull(a MailAddress) string {
	return formatMailAddr(a)
}

// formatRecipientList formats a slice of recipients, collapsing to "N, M, ... (K more)"
// when there are more than maxVisible. When compact=true, omits addresses.
func formatRecipientList(addrs []MailAddress, compact bool) string {
	const maxVisible = 3
	var parts []string
	for i, a := range addrs {
		if i >= maxVisible {
			parts = append(parts, fmt.Sprintf("... (%d more)", len(addrs)-maxVisible))
			break
		}
		if compact {
			parts = append(parts, a.Name)
		} else {
			parts = append(parts, formatMailAddr(a))
		}
	}
	return strings.Join(parts, ", ")
}

// getWithConsistency performs a GET with the ConsistencyLevel: eventual header
// required for $search queries.
func (c *Client) getWithConsistency(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.fullURL(path), nil)
	if err != nil {
		return fmt.Errorf("build request GET %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("ConsistencyLevel", "eventual")

	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("graph GET %s: %w", path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(raw)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return &HTTPError{StatusCode: resp.StatusCode, Body: snippet}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}
