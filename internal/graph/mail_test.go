package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// withTestServer starts an httptest server and returns a Client configured to
// use it as the base URL. The cleanup function closes the test server.
func withTestServer(t *testing.T, handler http.Handler) (*Client, func()) {
	t.Helper()
	ts := httptest.NewServer(handler)
	c := &Client{
		hc:      ts.Client(),
		token:   "test-token",
		baseURL: ts.URL,
	}
	return c, ts.Close
}
// stubMsg returns a minimal Graph message JSON object.
func stubMsg(id, convID, subject string, isRead bool, received string) map[string]any {
	return map[string]any{
		"id":               id,
		"conversationId":   convID,
		"subject":          subject,
		"isRead":           isRead,
		"hasAttachments":   false,
		"bodyPreview":      "preview text",
		"receivedDateTime": received,
		"from":             map[string]any{"emailAddress": map[string]any{"name": "Alice", "address": "alice@example.com"}},
		"toRecipients":     []any{},
		"ccRecipients":     []any{},
		"body":             map[string]any{"contentType": "text", "content": "message body"},
	}
}

// ---------------------------------------------------------------------------
// ListMessages
// ---------------------------------------------------------------------------

func TestListMessages_HappyPath(t *testing.T) {
	msgs := []map[string]any{
		stubMsg("id1", "conv1", "Subject One", false, "2026-06-01T10:00:00Z"),
		stubMsg("id2", "conv2", "Subject Two", true, "2026-06-01T09:00:00Z"),
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"value": msgs})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	result, nextLink, err := ListMessages(context.Background(), c, ListMessagesOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages error: %v", err)
	}
	if nextLink != "" {
		t.Errorf("expected no nextLink; got %q", nextLink)
	}
	if len(result) != 2 {
		t.Fatalf("expected 2 messages; got %d", len(result))
	}
	if result[0].Subject != "Subject One" {
		t.Errorf("expected Subject One first; got %q", result[0].Subject)
	}
}

func TestListMessages_ConversationDedup(t *testing.T) {
	// Two messages in the same conversation; only the newest should survive.
	msgs := []map[string]any{
		stubMsg("id1", "same-conv", "Re: Topic", false, "2026-06-01T10:00:00Z"),
		stubMsg("id2", "same-conv", "Topic", true, "2026-06-01T09:00:00Z"),
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"value": msgs})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	result, _, err := ListMessages(context.Background(), c, ListMessagesOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListMessages error: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1 deduplicated conversation; got %d", len(result))
	}
	if result[0].ThreadCount != 2 {
		t.Errorf("expected ThreadCount=2; got %d", result[0].ThreadCount)
	}
	// Should keep the newer message (id1).
	if result[0].ID != "id1" {
		t.Errorf("expected newer message id1 to be kept; got %q", result[0].ID)
	}
}

func TestListMessages_Pagination(t *testing.T) {
	nextURL := "https://graph.microsoft.com/v1.0/me/messages?$skip=20"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"value":           []any{stubMsg("id1", "conv1", "S", false, "2026-06-01T10:00:00Z")},
			"@odata.nextLink": nextURL,
		})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	_, nextLink, err := ListMessages(context.Background(), c, ListMessagesOptions{Limit: 1})
	if err != nil {
		t.Fatalf("ListMessages error: %v", err)
	}
	if nextLink != nextURL {
		t.Errorf("expected nextLink=%q; got %q", nextURL, nextLink)
	}
}

// ---------------------------------------------------------------------------
// GetMessage
// ---------------------------------------------------------------------------

func TestGetMessage_HappyPath(t *testing.T) {
	msgID := "AAMkTestID123"
	expected := stubMsg(msgID, "conv1", "Test Subject", false, "2026-06-01T14:00:00Z")
	expected["body"] = map[string]any{"contentType": "html", "content": "<p>Hello</p>"}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(expected)
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	msg, err := GetMessage(context.Background(), c, msgID, false)
	if err != nil {
		t.Fatalf("GetMessage error: %v", err)
	}
	if msg.ID != msgID {
		t.Errorf("expected ID=%q; got %q", msgID, msg.ID)
	}
	if msg.Subject != "Test Subject" {
		t.Errorf("expected Subject=%q; got %q", "Test Subject", msg.Subject)
	}
	// Body should have been converted from HTML to Markdown.
	if strings.Contains(msg.Body, "<p>") {
		t.Errorf("expected HTML converted to Markdown; body still contains <p>: %q", msg.Body)
	}
}

func TestGetMessage_RawHTML(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":               "id1",
			"conversationId":   "conv1",
			"subject":          "S",
			"isRead":           false,
			"hasAttachments":   false,
			"bodyPreview":      "",
			"receivedDateTime": "2026-06-01T10:00:00Z",
			"from":             map[string]any{"emailAddress": map[string]any{"name": "A", "address": "a@b.com"}},
			"toRecipients":     []any{},
			"ccRecipients":     []any{},
			"body":             map[string]any{"contentType": "html", "content": "<p>Raw HTML</p>"},
		})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	msg, err := GetMessage(context.Background(), c, "id1", true)
	if err != nil {
		t.Fatalf("GetMessage (rawHTML) error: %v", err)
	}
	if !strings.Contains(msg.Body, "<p>") {
		t.Errorf("expected raw HTML body; got %q", msg.Body)
	}
}

// ---------------------------------------------------------------------------
// ListThread
// ---------------------------------------------------------------------------

func TestListThread_ClientSideSort(t *testing.T) {
	// Return messages out-of-order; ListThread should sort oldest→newest.
	msgs := []map[string]any{
		stubMsg("id3", "conv1", "Re: Re:", false, "2026-06-01T12:00:00Z"),
		stubMsg("id1", "conv1", "Original", false, "2026-06-01T10:00:00Z"),
		stubMsg("id2", "conv1", "Re:", false, "2026-06-01T11:00:00Z"),
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify $filter is set and $orderby is NOT set.
		q := r.URL.Query()
		if filter := q.Get("$filter"); !strings.Contains(filter, "conversationId") {
			t.Errorf("expected $filter with conversationId; got %q", filter)
		}
		if q.Get("$orderby") != "" {
			t.Errorf("expected no $orderby for thread query; got %q", q.Get("$orderby"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"value": msgs})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	result, _, err := ListThread(context.Background(), c, ListThreadOptions{ConversationID: "conv1"})
	if err != nil {
		t.Fatalf("ListThread error: %v", err)
	}
	if len(result) != 3 {
		t.Fatalf("expected 3 messages; got %d", len(result))
	}
	// Should be sorted oldest → newest.
	if result[0].ID != "id1" || result[1].ID != "id2" || result[2].ID != "id3" {
		t.Errorf("expected order id1,id2,id3; got %s,%s,%s", result[0].ID, result[1].ID, result[2].ID)
	}
}

func TestListThread_QuoteStripped(t *testing.T) {
	msgs := []map[string]any{
		{
			"id":               "id1",
			"conversationId":   "conv1",
			"subject":          "S",
			"isRead":           false,
			"hasAttachments":   false,
			"bodyPreview":      "",
			"receivedDateTime": "2026-06-01T10:00:00Z",
			"from":             map[string]any{"emailAddress": map[string]any{"name": "A", "address": "a@b.com"}},
			"toRecipients":     []any{},
			"ccRecipients":     []any{},
			"body": map[string]any{
				"contentType": "text",
				"content":     "Approved!\n\nFrom: Alice <alice@example.com>\nOriginal quote here.",
			},
		},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"value": msgs})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	result, _, err := ListThread(context.Background(), c, ListThreadOptions{ConversationID: "conv1"})
	if err != nil {
		t.Fatalf("ListThread error: %v", err)
	}
	if strings.Contains(result[0].Body, "Original quote here") {
		t.Errorf("expected quoted reply stripped; body: %q", result[0].Body)
	}
	if !strings.Contains(result[0].Body, "Approved!") {
		t.Errorf("expected 'Approved!' preserved; body: %q", result[0].Body)
	}
}

// ---------------------------------------------------------------------------
// SearchMessages — ConsistencyLevel header check
// ---------------------------------------------------------------------------

func TestSearchMessages_ConsistencyHeader(t *testing.T) {
	var gotHeader string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("ConsistencyLevel")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"value": []any{}})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	opts := SearchMessagesOptions{Query: "test", Limit: 5}
	_, _ = SearchMessages(context.Background(), c, opts)

	if gotHeader != "eventual" {
		t.Errorf("expected ConsistencyLevel=eventual; got %q", gotHeader)
	}
}

func TestSearchMessages_FromFilter(t *testing.T) {
	msgs := []map[string]any{
		stubMsg("id1", "conv1", "Invoice", false, "2026-06-01T10:00:00Z"),
		stubMsg("id2", "conv2", "Invoice Re:", false, "2026-06-01T09:00:00Z"),
	}
	// Patch from addresses.
	msgs[0]["from"] = map[string]any{"emailAddress": map[string]any{
		"name": "Finance", "address": "finance@contoso.com",
	}}
	msgs[1]["from"] = map[string]any{"emailAddress": map[string]any{
		"name": "Other", "address": "other@example.com",
	}}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"value": msgs})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	opts := SearchMessagesOptions{Query: "invoice", FromAddr: "finance@contoso.com", Limit: 25}
	result, err := SearchMessages(context.Background(), c, opts)
	if err != nil {
		t.Fatalf("SearchMessages error: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1 result after from-filter; got %d", len(result))
	}
	if !strings.Contains(strings.ToLower(result[0].From.Address), "finance@contoso.com") {
		t.Errorf("expected only finance@contoso.com in results; got %q", result[0].From.Address)
	}
}

// ---------------------------------------------------------------------------
// FormatMailMessageJSON
// ---------------------------------------------------------------------------

func TestFormatMailMessageJSON_Fields(t *testing.T) {
	m := MailMessage{
		ID:             "AAMkNativeID",
		ConversationID: "AAQkConvID",
		Subject:        "Test Subject",
		IsRead:         true,
		HasAttachments: false,
		BodyPreview:    "preview",
		ReceivedAt:     time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC),
		From:           MailAddress{Name: "Alice", Address: "alice@example.com"},
		Body:           "Markdown body",
	}

	j := FormatMailMessageJSON(m, false, false)
	if j.ID != m.ID {
		t.Errorf("ID mismatch: %q != %q", j.ID, m.ID)
	}
	if j.ShortID == "" {
		t.Error("expected ShortID to be set")
	}
	if !strings.HasPrefix(j.ShortID, "mail:") {
		t.Errorf("expected ShortID to start with 'mail:'; got %q", j.ShortID)
	}
	if j.ConversationShortID == "" || !strings.HasPrefix(j.ConversationShortID, "thread:") {
		t.Errorf("expected ConversationShortID with 'thread:' prefix; got %q", j.ConversationShortID)
	}
	if j.Body != "" {
		t.Errorf("expected Body empty when includeBody=false; got %q", j.Body)
	}
	if j.BodyPreview != "preview" {
		t.Errorf("expected BodyPreview=%q; got %q", "preview", j.BodyPreview)
	}
}

func TestFormatMailMessageJSON_WithBody(t *testing.T) {
	m := MailMessage{
		ID:             "id1",
		ConversationID: "conv1",
		ReceivedAt:     time.Now(),
		Body:           "Full body text",
	}
	j := FormatMailMessageJSON(m, true, false)
	if j.Body != "Full body text" {
		t.Errorf("expected Body=%q; got %q", "Full body text", j.Body)
	}
	if j.BodyPreview != "" {
		t.Errorf("expected BodyPreview empty when includeBody=true; got %q", j.BodyPreview)
	}
}

func TestFormatMailMessageJSON_ThreadCount(t *testing.T) {
	m := MailMessage{
		ID:             "id1",
		ConversationID: "conv1",
		ReceivedAt:     time.Now(),
		ThreadCount:    5,
	}
	j := FormatMailMessageJSON(m, false, true)
	if j.ThreadCount != 5 {
		t.Errorf("expected ThreadCount=5; got %d", j.ThreadCount)
	}
}

// ---------------------------------------------------------------------------
// buildListMessagesURL
// ---------------------------------------------------------------------------

func TestBuildListMessagesURL_UnreadFilter(t *testing.T) {
	u := buildListMessagesURL(ListMessagesOptions{Unread: true, Limit: 10})
	if !strings.Contains(u, "isRead+eq+false") && !strings.Contains(u, "isRead%20eq%20false") &&
		!strings.Contains(u, "isRead eq false") {
		t.Errorf("expected isRead filter in URL; got %q", u)
	}
}

func TestBuildListMessagesURL_SinceFilter(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	u := buildListMessagesURL(ListMessagesOptions{Since: since, Limit: 10})
	if !strings.Contains(u, "2026-06-01") {
		t.Errorf("expected since date in URL; got %q", u)
	}
	if !strings.Contains(u, "receivedDateTime") {
		t.Errorf("expected receivedDateTime in URL; got %q", u)
	}
}

func TestBuildListMessagesURL_OrderbyDesc(t *testing.T) {
	u := buildListMessagesURL(ListMessagesOptions{Limit: 20})
	if !strings.Contains(u, "receivedDateTime") || !strings.Contains(u, "desc") {
		t.Errorf("expected orderby receivedDateTime desc; got %q", u)
	}
}

// ---------------------------------------------------------------------------
// formatRecipientList
// ---------------------------------------------------------------------------

func TestFormatRecipientList_Collapse(t *testing.T) {
	addrs := []MailAddress{
		{Name: "A", Address: "a@x.com"},
		{Name: "B", Address: "b@x.com"},
		{Name: "C", Address: "c@x.com"},
		{Name: "D", Address: "d@x.com"},
	}
	got := formatRecipientList(addrs, false)
	if !strings.Contains(got, "1 more") {
		t.Errorf("expected collapse with '1 more'; got %q", got)
	}
}

func TestFormatRecipientList_Single(t *testing.T) {
	addrs := []MailAddress{{Name: "Alice", Address: "alice@example.com"}}
	got := formatRecipientList(addrs, false)
	if !strings.Contains(got, "Alice") {
		t.Errorf("expected Alice in output; got %q", got)
	}
}

// ---------------------------------------------------------------------------
// WritePagination
// ---------------------------------------------------------------------------

func TestWritePagination_EmptyNextLink(t *testing.T) {
	var b strings.Builder
	if err := WritePagination(&b, ""); err != nil {
		t.Fatalf("WritePagination error: %v", err)
	}
	if b.String() != "" {
		t.Errorf("expected no output for empty nextLink; got %q", b.String())
	}
}

func TestWritePagination_WithNextLink(t *testing.T) {
	var b strings.Builder
	cursor := "https://graph.microsoft.com/v1.0/me/messages?$skip=20"
	if err := WritePagination(&b, cursor); err != nil {
		t.Fatalf("WritePagination error: %v", err)
	}
	if !strings.Contains(b.String(), "_pagination") {
		t.Errorf("expected _pagination in output; got %q", b.String())
	}
	if !strings.Contains(b.String(), cursor) {
		t.Errorf("expected cursor in output; got %q", b.String())
	}
}

// ---------------------------------------------------------------------------
// WellKnownFolderID
// ---------------------------------------------------------------------------

func TestWellKnownFolderID_KnownSent(t *testing.T) {
	id, ok := WellKnownFolderID("SENT")
	if !ok {
		t.Fatal("expected 'SENT' to be recognised")
	}
	if id != "sentitems" {
		t.Errorf("expected %q; got %q", "sentitems", id)
	}
}

func TestWellKnownFolderID_Unknown(t *testing.T) {
	id, ok := WellKnownFolderID("nope")
	if ok {
		t.Errorf("expected 'nope' to be unrecognised; got id=%q", id)
	}
}

// ---------------------------------------------------------------------------
// FormatMailFolders
// ---------------------------------------------------------------------------

func TestFormatMailFolders_Output(t *testing.T) {
	t.Run("top-level listing", func(t *testing.T) {
		folders := []MailFolder{
			{ID: "folder-native-id-001", DisplayName: "Inbox", TotalItemCount: 42, UnreadItemCount: 3},
			{ID: "folder-native-id-002", DisplayName: "Archive", TotalItemCount: 118, UnreadItemCount: 0, ChildFolderCount: 2},
		}

		var b strings.Builder
		FormatMailFolders(&b, folders, nil, false, "")
		out := b.String()

		if !strings.Contains(out, "Mail folders") {
			t.Errorf("expected header; got:\n%s", out)
		}
		if !strings.Contains(out, "Inbox") {
			t.Errorf("expected 'Inbox' in output; got:\n%s", out)
		}
		if !strings.Contains(out, "Archive") {
			t.Errorf("expected 'Archive' in output; got:\n%s", out)
		}
		if !strings.Contains(out, "42") {
			t.Errorf("expected total count 42; got:\n%s", out)
		}
		if !strings.Contains(out, "3") {
			t.Errorf("expected unread count 3; got:\n%s", out)
		}
		if !strings.Contains(out, "→ teamscli mail list --in folder:") {
			t.Errorf("expected drill-down hint; got:\n%s", out)
		}
		// Inline id on same line as folder name.
		if !strings.Contains(out, "(id: folder:") {
			t.Errorf("expected inline '(id: folder:...)'; got:\n%s", out)
		}
		// Single drill-down example present.
		if !strings.Contains(out, "To list messages in a folder:") {
			t.Errorf("expected hint block header; got:\n%s", out)
		}
		// Hint comes AFTER the table.
		tableIdx := strings.Index(out, "Inbox")
		hintIdx := strings.Index(out, "To list messages")
		if tableIdx < 0 || hintIdx < 0 || hintIdx <= tableIdx {
			t.Errorf("expected hint to appear after folder table; tableIdx=%d hintIdx=%d", tableIdx, hintIdx)
		}
		// Subfolder count visible for Archive (2 subfolders).
		if !strings.Contains(out, "2 subfolder(s)") {
			t.Errorf("expected '2 subfolder(s)' for Archive; got:\n%s", out)
		}
		// Navigation examples present.
		if !strings.Contains(out, "--parent") {
			t.Errorf("expected '--parent' example in output; got:\n%s", out)
		}
		if !strings.Contains(out, "--recursive") {
			t.Errorf("expected '--recursive' example in output; got:\n%s", out)
		}
	})

	t.Run("child listing with parentLabel", func(t *testing.T) {
		folders := []MailFolder{
			{ID: "folder-native-id-003", DisplayName: "2024", TotalItemCount: 10, UnreadItemCount: 0},
		}
		var b strings.Builder
		FormatMailFolders(&b, folders, nil, false, "folder:1a2b3c4d")
		out := b.String()
		if !strings.Contains(out, "Child folders of folder:1a2b3c4d") {
			t.Errorf("expected child header; got:\n%s", out)
		}
		if strings.Contains(out, "Mail folders ·") {
			t.Errorf("expected no top-level header when parentLabel set; got:\n%s", out)
		}
	})
}

// ---------------------------------------------------------------------------
// FormatMailList — header selection
// ---------------------------------------------------------------------------

func TestFormatMailList_Header_FolderLabel(t *testing.T) {
	opts := ListMessagesOptions{FolderLabel: "archive"}
	var b strings.Builder
	FormatMailList(&b, nil, "", nil, false, opts, "teamscli mail list")
	out := b.String()
	if !strings.HasPrefix(out, "Folder: archive") {
		t.Errorf("expected header 'Folder: archive'; got %q", out[:min(len(out), 30)])
	}
}

func TestFormatMailList_Header_SentItems(t *testing.T) {
	opts := ListMessagesOptions{}
	var b strings.Builder
	FormatMailList(&b, nil, "", nil, false, opts, "teamscli mail sent")
	out := b.String()
	if !strings.HasPrefix(out, "Sent Items") {
		t.Errorf("expected header 'Sent Items'; got %q", out[:min(len(out), 30)])
	}
}

func TestFormatMailList_Header_DefaultInbox(t *testing.T) {
	opts := ListMessagesOptions{}
	var b strings.Builder
	FormatMailList(&b, nil, "", nil, false, opts, "teamscli mail list")
	out := b.String()
	if !strings.HasPrefix(out, "Inbox") {
		t.Errorf("expected header 'Inbox'; got %q", out[:min(len(out), 20)])
	}
}

// ---------------------------------------------------------------------------
// buildMailListNextHint — --in flag reconstruction
// ---------------------------------------------------------------------------

func TestBuildMailListNextHint_WithFolderLabel(t *testing.T) {
	opts := ListMessagesOptions{FolderLabel: "archive"}
	hint := buildMailListNextHint(opts, "cursor:abcd1234", "teamscli mail list")
	if !strings.Contains(hint, "--in archive") {
		t.Errorf("expected '--in archive' in hint; got %q", hint)
	}
	if !strings.Contains(hint, "--cursor cursor:abcd1234") {
		t.Errorf("expected '--cursor cursor:abcd1234' in hint; got %q", hint)
	}
}

func TestBuildMailListNextHint_WithoutFolderLabel(t *testing.T) {
	opts := ListMessagesOptions{}
	hint := buildMailListNextHint(opts, "cursor:abcd1234", "teamscli mail list")
	if strings.Contains(hint, "--in") {
		t.Errorf("expected no '--in' flag when FolderLabel empty; got %q", hint)
	}
}

// min is defined locally to avoid a Go version constraint on slices.min.
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Ensure the test file compiles even if some helpers aren't used.
var _ = fmt.Sprintf

// ---------------------------------------------------------------------------
// FormatMailFolderTree
// ---------------------------------------------------------------------------

func TestFormatMailFolderTree(t *testing.T) {
	nodes := []FolderNode{
		{Folder: MailFolder{ID: "folder-a", DisplayName: "Inbox", TotalItemCount: 5, UnreadItemCount: 1}, Depth: 0},
		{Folder: MailFolder{ID: "folder-b", DisplayName: "2024", TotalItemCount: 3, UnreadItemCount: 0}, Depth: 1},
		{Folder: MailFolder{ID: "folder-c", DisplayName: "Q1", TotalItemCount: 1, UnreadItemCount: 0}, Depth: 2},
	}
	var b strings.Builder
	FormatMailFolderTree(&b, nodes, nil, false)
	out := b.String()

	if !strings.Contains(out, "Inbox") {
		t.Errorf("expected 'Inbox' in tree; got:\n%s", out)
	}
	// Depth-1 node gets a connector (├── or └──).
	if !strings.Contains(out, "── 2024") {
		t.Errorf("expected connector + '2024'; got:\n%s", out)
	}
	// Depth-2 node gets a connector prefixed by ancestor continuation.
	if !strings.Contains(out, "── Q1") {
		t.Errorf("expected connector + 'Q1'; got:\n%s", out)
	}
	// Each node contains an id reference.
	if !strings.Contains(out, "id: folder:") {
		t.Errorf("expected 'id: folder:' in tree; got:\n%s", out)
	}
	// Tree mode must NOT contain subfolder count text.
	if strings.Contains(out, "subfolder(s)") {
		t.Errorf("expected no 'subfolder(s)' in tree mode; got:\n%s", out)
	}
	// 2024 is the only child of Inbox (last child) → └──
	if !strings.Contains(out, "└── 2024") {
		t.Errorf("expected '└── 2024' (last child connector); got:\n%s", out)
	}
}

// ---------------------------------------------------------------------------
// ListChildFolders
// ---------------------------------------------------------------------------

func TestListChildFolders(t *testing.T) {
	parentID := "folder-parent-001"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/me/mailFolders/"+parentID+"/childFolders" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"value": []map[string]any{
				{"id": "child-001", "displayName": "Child One", "totalItemCount": 5, "unreadItemCount": 1, "childFolderCount": 0},
				{"id": "child-002", "displayName": "Child Two", "totalItemCount": 3, "unreadItemCount": 0, "childFolderCount": 0},
			},
		})
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	folders, err := ListChildFolders(context.Background(), c, parentID, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(folders) != 2 {
		t.Fatalf("expected 2 folders; got %d", len(folders))
	}
	if folders[0].DisplayName != "Child One" {
		t.Errorf("expected 'Child One'; got %q", folders[0].DisplayName)
	}
}

// ---------------------------------------------------------------------------
// WalkFolders — pre-order verification
// ---------------------------------------------------------------------------

func TestWalkFolders_PreOrder(t *testing.T) {
	// Topology: A (childCount=1), B (childCount=0); A has child A1 (childCount=0).
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/me/mailFolders":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "folder-A", "displayName": "A", "totalItemCount": 10, "unreadItemCount": 2, "childFolderCount": 1},
					{"id": "folder-B", "displayName": "B", "totalItemCount": 5, "unreadItemCount": 0, "childFolderCount": 0},
				},
			})
		case "/me/mailFolders/folder-A/childFolders":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "folder-A1", "displayName": "A1", "totalItemCount": 3, "unreadItemCount": 1, "childFolderCount": 0},
				},
			})
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	c, cleanup := withTestServer(t, handler)
	defer cleanup()

	nodes, err := WalkFolders(context.Background(), c, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(nodes) != 3 {
		t.Fatalf("expected 3 nodes; got %d: %+v", len(nodes), nodes)
	}
	// Pre-order: A(depth0), A1(depth1), B(depth0).
	if nodes[0].Folder.DisplayName != "A" || nodes[0].Depth != 0 {
		t.Errorf("node[0] expected A(depth0); got %+v", nodes[0])
	}
	if nodes[1].Folder.DisplayName != "A1" || nodes[1].Depth != 1 {
		t.Errorf("node[1] expected A1(depth1); got %+v", nodes[1])
	}
	if nodes[2].Folder.DisplayName != "B" || nodes[2].Depth != 0 {
		t.Errorf("node[2] expected B(depth0); got %+v", nodes[2])
	}
}
